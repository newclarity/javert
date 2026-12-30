package publish

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeployBranch(t *testing.T) {
	const deploys = "jobs: {deploy: {steps: [{run: ./up.sh}]}}\n"
	for name, tt := range map[string]struct {
		workflows []string
		want      string
	}{
		"no workflow":                    {nil, "usual"},
		"a list":                         {[]string{"on: {push: {branches: [live]}}\n" + deploys}, "live"},
		"every branch":                   {[]string{"on: push\n" + deploys}, "usual"},
		"every branch, among others":     {[]string{"on: [push, workflow_dispatch]\n" + deploys}, "usual"},
		"push without more":              {[]string{"on:\n  push:\n  workflow_dispatch:\n" + deploys}, "usual"},
		"only when asked":                {[]string{"on: workflow_dispatch\n" + deploys}, "usual"},
		"only tags":                      {[]string{"on: {push: {tags: ['v*']}}\n" + deploys}, "usual"},
		"a wildcard":                     {[]string{"on: {push: {branches: ['release/**']}}\n" + deploys}, "usual"},
		"a test beside it":               {[]string{"on: {push: {branches: [dev]}}\njobs: {test: {steps: [{run: go test}]}}\n", "on: {push: {branches: [live]}}\n" + deploys}, "live"},
		"two that agree":                 {[]string{"on: {push: {branches: [live]}}\n" + deploys, "on: {push: {branches: [live]}}\n" + deploys}, "live"},
		"two that do not":                {[]string{"on: {push: {branches: [live]}}\n" + deploys, "on: {push: {branches: [stage]}}\n" + deploys}, "live, stage"},
		"known by what it uses":          {[]string{"on: {push: {branches: [live]}}\njobs: {x: {steps: [{uses: some/deploy-action@v1}]}}\n"}, "live"},
		"known by what it runs":          {[]string{"on: {push: {branches: [live]}}\njobs: {x: {steps: [{run: 'rsync -a public/ host:'}]}}\n"}, "live"},
		"broken, beside one that is not": {[]string{"on: [", "on: {push: {branches: [live]}}\n" + deploys}, "live"},
	} {
		dir := t.TempDir()
		err := os.MkdirAll(filepath.Join(dir, workflows), 0o755)
		for i, text := range tt.workflows {
			if err == nil {
				err = os.WriteFile(filepath.Join(dir, workflows, string(rune('a'+i))+".yml"), []byte(text), 0o644)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		names, every, err := deployBranches(dir)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pickBranch(names, every, "usual")
		if err != nil {
			got = err.Error()
		}
		if got != tt.want && !(strings.Contains(tt.want, ",") && strings.Contains(got, "("+tt.want+")") && strings.Contains(got, "publish.branch")) {
			t.Errorf("%s: got %s, want %s", name, got, tt.want)
		}
	}
}
