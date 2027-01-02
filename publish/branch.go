package publish

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// workflow is the part of a GitHub workflow that says when it runs and what it
// is for.
type workflow struct {
	Name string `yaml:"name"`
	On   any    `yaml:"on"`
	Jobs map[string]struct {
		Name        string `yaml:"name"`
		Environment any    `yaml:"environment"`
		Uses        string `yaml:"uses"`
		Steps       []struct {
			Name string `yaml:"name"`
			Uses string `yaml:"uses"`
			Run  string `yaml:"run"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

// deploying matches what workflows that put a site online have in the names of
// their jobs and steps, or in their commands.
var deploying = regexp.MustCompile(`(?i)\b(deploy\w*|publish\w*)\b|pages|rsync|git push|\bs3 sync\b`)

// deploys reports whether a workflow seems to put something online.
func (w workflow) deploys() bool {
	texts := []string{w.Name}
	for id, job := range w.Jobs {
		texts = append(texts, id, job.Name, job.Uses)
		for _, step := range job.Steps {
			texts = append(texts, step.Name, step.Uses, step.Run)
		}
	}
	return slices.ContainsFunc(texts, deploying.MatchString)
}

// branches returns the branches that a push must be to for the workflow to
// run. every is true if any branch will do.
func (w workflow) branches() (names []string, every, onPush bool) {
	// Whether a member is there matters, even if it is empty.
	var push struct {
		Branches *[]string `yaml:"branches"`
		Tags     any       `yaml:"tags"`
	}
	var data []byte
	var err error

	switch on := w.On.(type) {
	case string:
		every = on == "push"
	case []any:
		every = slices.Contains(on, any("push"))
	case map[string]any:
		_, onPush = on["push"]
		data, err = yaml.Marshal(on["push"])
	}
	if every || !onPush {
		onPush = every
		goto end
	}
	if err == nil {
		err = yaml.Unmarshal(data, &push)
	}
	if err != nil {
		// GitHub would not run it either.
		onPush = false
		goto end
	}
	if push.Branches != nil {
		names = *push.Branches
	}
	every = push.Branches == nil && push.Tags == nil
	onPush = push.Branches != nil || every
end:
	return names, every, onPush
}

// deployBranches returns the branches that a site's workflows deploy from. A
// name can have wildcards. any is true if a workflow deploys from every
// branch.
func deployBranches(root string) (names []string, anyBranch bool, err error) {
	var files []string
	var data []byte

	files, err = workflowFiles(root)
	if err != nil {
		goto end
	}
	for _, file := range files {
		var w workflow
		data, err = os.ReadFile(file)
		if err != nil {
			goto end
		}
		if yaml.Unmarshal(data, &w) != nil || !w.deploys() {
			// GitHub does not run a file that is not valid either.
			continue
		}
		branches, every, onPush := w.branches()
		if !onPush {
			continue
		}
		anyBranch = anyBranch || every
		for _, name := range branches {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
end:
	return names, anyBranch, err
}

// workflowFiles returns the files with a site's workflows.
func workflowFiles(root string) (files []string, err error) {
	for _, ext := range []string{"*.yml", "*.yaml"} {
		var found []string
		found, err = filepath.Glob(filepath.Join(root, filepath.FromSlash(workflows), ext))
		if err != nil {
			break
		}
		files = append(files, found...)
	}
	return files, err
}

// pickBranch chooses the branch to push to. usual is the remote's default.
func pickBranch(names []string, anyBranch bool, usual string) (branch string, err error) {
	var plain []string

	for _, name := range names {
		if strings.HasPrefix(name, "!") {
			continue
		}
		if strings.ContainsAny(name, "*?+[") {
			anyBranch = true
			continue
		}
		plain = append(plain, name)
	}
	switch {
	case len(plain) == 1:
		branch = plain[0]
	case len(plain) > 1:
		err = refuse(DeployBranchUnknown, "The site is deployed from more than one branch ("+strings.Join(plain, ", ")+
			"). Set publish.branch in .javert/config.yaml to the one that Javert should push to", nil)
	case anyBranch, len(names) == 0:
		branch = usual
	}
	if err == nil && branch == "" {
		err = refuse(DeployBranchUnknown, "Nothing says which branch the site is deployed from. Set publish.branch in .javert/config.yaml", nil)
	}
	return branch, err
}
