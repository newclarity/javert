package localapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	apiv1 "github.com/newclarity/javert/api/v1"
	"github.com/newclarity/javert/internal/testgit"
	"github.com/newclarity/javert/sitefiles"
)

// object is a part of api/v1/openapi.yaml, or of a reply.
type object = map[string]any

// document is api/v1/openapi.yaml.
type document struct {
	object
}

var readDocument = sync.OnceValues(func() (d document, err error) {
	err = yaml.Unmarshal(apiv1.Document, &d.object)
	return d, err
})

func openDocument(t *testing.T) document {
	t.Helper()
	d, err := readDocument()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// at returns the part that the keys lead to, or nil. It follows references.
func (d document) at(from object, keys ...string) object {
	for _, key := range keys {
		next, _ := from[key].(object)
		from = d.follow(next)
	}
	return from
}

// follow returns what a reference stands for. In this document nothing but a
// schema may have more beside one.
func (d document) follow(part object) object {
	for {
		name, ok := part["$ref"].(string)
		if !ok {
			return part
		}
		part = d.object
		for key := range strings.SplitSeq(strings.TrimPrefix(name, "#/"), "/") {
			part, _ = part[key].(object)
		}
		if part == nil {
			panic("api/v1/openapi.yaml has nothing at " + name)
		}
	}
}

// operation is one request that the document describes.
type operation struct {
	object
	method, path string
	// parameters holds those of its path too.
	parameters []object
}

func (o operation) name() string { return o.method + " " + o.path }

// in returns the parameters of one place, by name.
func (o operation) in(place string) (found map[string]object) {
	found = map[string]object{}
	for _, p := range o.parameters {
		if p["in"] == place {
			found[p["name"].(string)] = p
		}
	}
	return found
}

func (d document) operations() (list []operation) {
	for path := range d.at(d.object, "paths") {
		item := d.at(d.object, "paths", path)
		for _, method := range []string{"get", "head", "post", "put", "patch", "delete", "options"} {
			if item[method] == nil {
				continue
			}
			o := operation{object: d.at(item, method), method: strings.ToUpper(method), path: path}
			for _, from := range []object{item, o.object} {
				some, _ := from["parameters"].([]any)
				for _, p := range some {
					o.parameters = append(o.parameters, d.follow(p.(object)))
				}
			}
			list = append(list, o)
		}
	}
	return list
}

// find returns the operation for a request, if there is one.
func (d document) find(method, path string) (found operation, ok bool) {
	parts := strings.Split(path, "/")
	for _, o := range d.operations() {
		same := o.method == method && slices.EqualFunc(strings.Split(basePath+o.path, "/"), parts, func(want, got string) bool {
			return want == got || strings.HasPrefix(want, "{") && got != ""
		})
		if same {
			return o, true
		}
	}
	return found, false
}

// notChecked are the keywords that only inform.
var notChecked = []string{"description", "format", "default"}

// check returns what is wrong with a value. It knows only the part of JSON
// Schema that the document uses, and complains about the rest. Unlike JSON
// Schema, it refuses members that are not described, unless the schema has
// additionalProperties.
func (d document) check(where string, schema object, value any) (wrong []string) {
	members, isObject := value.(object)
	if isObject {
		known := map[string]bool{}
		if !d.learnMembers(schema, known) {
			for name := range members {
				if !known[name] {
					wrong = append(wrong, where+"."+name+" is not described")
				}
			}
		}
	}
	return append(wrong, d.checkKeywords(where, schema, value)...)
}

// learnMembers collects the members a schema describes, and reports whether
// others may be there.
func (d document) learnMembers(schema object, known map[string]bool) (open bool) {
	schema = d.follow(schema)
	for name := range d.at(schema, "properties") {
		known[name] = true
	}
	more, there := schema["additionalProperties"]
	open = there && more != false
	// Each of these says for itself what may be there.
	open = open || schema["oneOf"] != nil
	parts, _ := schema["allOf"].([]any)
	for _, part := range parts {
		open = d.learnMembers(part.(object), known) || open
	}
	return open
}

func (d document) checkKeywords(where string, schema object, value any) (wrong []string) {
	schema = d.follow(schema)
	bad := func(format string, args ...any) {
		wrong = append(wrong, where+" "+fmt.Sprintf(format, args...))
	}
	text, isText := value.(string)
	number, isNumber := value.(float64)
	list, isList := value.([]any)
	members, isObject := value.(object)
	for keyword, want := range schema {
		switch keyword {
		case "type":
			types, several := want.([]any)
			if !several {
				types = []any{want}
			}
			if !slices.ContainsFunc(types, func(name any) bool { return hasType(value, name.(string)) }) {
				bad("is %v, not of type %v", value, want)
			}
		case "enum":
			if !slices.Contains(want.([]any), value) {
				bad("is %v, not one of %v", value, want)
			}
		case "pattern":
			if isText && !regexp.MustCompile(want.(string)).MatchString(text) {
				bad("is %q, which does not match %v", text, want)
			}
		case "minLength":
			if isText && len([]rune(text)) < want.(int) {
				bad("is too short")
			}
		case "maxLength":
			if isText && len([]rune(text)) > want.(int) {
				bad("is too long")
			}
		case "minimum":
			if isNumber && number < float64(want.(int)) {
				bad("is %v, less than %v", number, want)
			}
		case "maximum":
			if isNumber && number > float64(want.(int)) {
				bad("is %v, more than %v", number, want)
			}
		case "required":
			for _, name := range want.([]any) {
				if _, there := members[name.(string)]; isObject && !there {
					bad("has no %v", name)
				}
			}
		case "properties":
			for name := range want.(object) {
				if member, there := members[name]; there {
					wrong = append(wrong, d.checkMember(where+"."+name, schema, name, member)...)
				}
			}
		case "additionalProperties":
			each, _ := want.(object)
			for name, member := range members {
				if each != nil && d.at(schema, "properties")[name] == nil {
					wrong = append(wrong, d.check(where+"."+name, each, member)...)
				}
			}
		case "items":
			for i := range list {
				wrong = append(wrong, d.check(where+"["+strconv.Itoa(i)+"]", want.(object), list[i])...)
			}
			if !isList {
				bad("is not a list")
			}
		case "oneOf":
			var reasons []string
			fits := 0
			for _, one := range want.([]any) {
				found := d.check(where, one.(object), value)
				if len(found) == 0 {
					fits++
				}
				// Most are of another kind; these are what is wrong with the right one.
				if members["kind"] == nil || !strings.Contains(strings.Join(found, " "), where+".kind is") {
					reasons = append(reasons, found...)
				}
			}
			if fits != 1 {
				bad("fits %d of the schemas: %q", fits, reasons)
			}
		case "allOf":
			for _, part := range want.([]any) {
				wrong = append(wrong, d.checkKeywords(where, part.(object), value)...)
			}
		default:
			if !slices.Contains(notChecked, keyword) {
				bad("has a schema with %q, which this test does not know", keyword)
			}
		}
	}
	if schema["format"] == "date-time" && isText {
		_, err := time.Parse(time.RFC3339, text)
		if err != nil {
			bad("is no time: %v", err)
		}
	}
	return wrong
}

// checkMember checks a member. `details` is described in two places, once
// without its members, so what is in it is left to checkDetails.
func (d document) checkMember(where string, schema object, name string, member any) []string {
	if name == "details" {
		return d.checkKeywords(where, d.at(schema, "properties", name), member)
	}
	return d.check(where, d.at(schema, "properties", name), member)
}

// checkDetails refuses details that the schema of a response does not name.
func (d document) checkDetails(schema object, value any) (wrong []string) {
	problem, _ := value.(object)
	details, _ := problem["details"].(object)
	known := object{}
	parts, _ := schema["allOf"].([]any)
	for _, part := range parts {
		maps.Copy(known, d.at(part.(object), "properties", "details", "properties"))
	}
	for name := range details {
		if known[name] == nil {
			wrong = append(wrong, "details."+name+" is not described")
		}
	}
	return wrong
}

func hasType(value any, name string) (ok bool) {
	switch name {
	case "string":
		_, ok = value.(string)
	case "boolean":
		_, ok = value.(bool)
	case "object":
		_, ok = value.(object)
	case "array":
		_, ok = value.([]any)
	case "null":
		ok = value == nil
	case "integer":
		number, isNumber := value.(float64)
		ok = isNumber && number == float64(int64(number))
	}
	return ok
}

// checkReply returns how a reply differs from the document. Every test in this
// package that sends a request uses it.
func (d document) checkReply(r reply, sent string) (wrong []string) {
	problem := d.at(d.object, "components", "schemas", "Problem")
	code := strconv.Itoa(r.StatusCode)
	o, described := d.find(r.Request.Method, r.Request.URL.EscapedPath())
	if !described {
		if !slices.Contains([]int{404, 405, 421}, r.StatusCode) {
			wrong = append(wrong, "the request is not described, but the status is "+code)
		}
		return append(wrong, d.check("the reply", problem, any(r.json))...)
	}
	response := d.at(o.object, "responses", code)
	if response == nil {
		return []string{"the status " + code + " is not described"}
	}
	for name, header := range d.at(response, "headers") {
		wrong = append(wrong, d.check("the header "+name, d.at(header.(object), "schema"), r.Header.Get(name))...)
	}
	content := d.at(response, "content")
	if content == nil && r.text != "" {
		wrong = append(wrong, "there should be no body")
	}
	if content != nil {
		schema := d.at(content, r.Header.Get("Content-Type"), "schema")
		if schema == nil {
			return append(wrong, "the type "+r.Header.Get("Content-Type")+" is not described")
		}
		value := any(r.json)
		if slices.Contains([]string{yamlType, bytesType, pngType}, r.Header.Get("Content-Type")) {
			value = r.text
		}
		wrong = append(wrong, d.check("the reply", schema, value)...)
		if r.StatusCode >= 400 {
			wrong = append(wrong, d.checkDetails(schema, any(r.json))...)
		}
	}
	request := d.at(o.object, "requestBody")
	if schema := d.at(request, "content", bytesType, "schema"); schema != nil {
		return append(wrong, d.check("the request", schema, sent)...)
	}
	if r.StatusCode < 300 && (sent != "" || request["required"] == true) {
		var body any
		err := json.Unmarshal([]byte(sent), &body)
		schema := d.at(request, "content", jsonType, "schema")
		if err != nil || schema == nil {
			return append(wrong, "the body that was sent is not described")
		}
		wrong = append(wrong, d.check("the request", schema, body)...)
	}
	return wrong
}

// TestDocumentHasEveryRoute compares the document with the service, both ways.
func TestDocumentHasEveryRoute(t *testing.T) {
	d := openDocument(t)
	described := map[string]operation{}
	for _, o := range d.operations() {
		described[o.name()] = o
	}
	for _, r := range (&Service{}).routeList() {
		name := r.method + " " + r.path
		o, ok := described[name]
		if !ok {
			t.Errorf("api/v1/openapi.yaml does not describe %s", name)
			continue
		}
		delete(described, name)
		got, want := slices.Sorted(maps.Keys(o.in("query"))), slices.Sorted(slices.Values(r.parameters))
		if !slices.Equal(got, want) {
			t.Errorf("%s has the parameters %q in the document, and %q in the service", name, got, want)
		}
		inPath := []string{}
		for _, m := range regexp.MustCompile(`\{(\w+)\}`).FindAllStringSubmatch(r.path, -1) {
			inPath = append(inPath, m[1])
		}
		if got := slices.Sorted(maps.Keys(o.in("path"))); !slices.Equal(got, slices.Sorted(slices.Values(inPath))) {
			t.Errorf("%s has the path parameters %q in the document", name, got)
		}
		// Only an empty list says that no token is needed.
		security, own := o.object["security"].([]any)
		if public := own && len(security) == 0; public != r.public {
			t.Errorf("%s needs no token: %v in the document, %v in the service", name, public, r.public)
		}
	}
	for name := range described {
		t.Errorf("api/v1/openapi.yaml describes %s, which the service does not have", name)
	}
	if token, _ := d.object["security"].([]any); len(token) != 1 {
		t.Error("the document does not ask for a token by default")
	}
}

func TestDocumentHasEveryProblem(t *testing.T) {
	d := openDocument(t)
	codes := func(schema object) (codes []string) {
		some, _ := schema["enum"].([]any)
		for _, code := range some {
			codes = append(codes, code.(string))
		}
		return codes
	}
	listed := codes(d.at(d.object, "components", "schemas", "ProblemCode"))
	if want := slices.Sorted(maps.Keys(problemKinds)); !slices.Equal(slices.Sorted(slices.Values(listed)), want) {
		t.Errorf("the document has the codes %q, and the service %q", listed, want)
	}
	for _, o := range d.operations() {
		for status := range d.at(o.object, "responses") {
			if status < "400" {
				continue
			}
			parts, _ := d.at(o.object, "responses", status, "content", problemType, "schema")["allOf"].([]any)
			found := 0
			for _, part := range parts {
				for _, code := range codes(d.at(part.(object), "properties", "code")) {
					found++
					if strconv.Itoa(problemKinds[code].status) != status {
						t.Errorf("%s: %s is not a %s", o.name(), code, status)
					}
				}
			}
			if found == 0 {
				t.Errorf("%s: the %s has no code", o.name(), status)
			}
		}
	}
}

func TestDocumentPortsAndExamples(t *testing.T) {
	d := openDocument(t)
	servers, _ := d.object["servers"].([]any)
	port := d.at(servers[0].(object), "variables", "port")
	ports := []any{}
	for _, p := range Ports() {
		ports = append(ports, strconv.Itoa(p))
	}
	if got, _ := port["enum"].([]any); !slices.Equal(got, ports) || port["default"] != ports[0] {
		t.Errorf("the document has the ports %v", port)
	}
	checked := 0
	checkExample := func(where string, content object) {
		for kind := range content {
			media := d.at(content, kind)
			if media["example"] == nil {
				continue
			}
			// As it would be in a reply.
			var value any
			data, err := json.Marshal(media["example"])
			if err == nil {
				err = json.Unmarshal(data, &value)
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, wrong := range d.check(where, d.at(media, "schema"), value) {
				t.Errorf("the example of %s", wrong)
			}
			checked++
		}
	}
	for _, o := range d.operations() {
		checkExample(o.name(), d.at(o.object, "requestBody", "content"))
		for status := range d.at(o.object, "responses") {
			checkExample(o.name()+" "+status, d.at(o.object, "responses", status, "content"))
		}
	}
	if checked < 15 {
		t.Errorf("only %d examples", checked)
	}
}

// TestEveryReplyIsDescribed gets a good reply to every request. That each is
// as the document says is checked where it arrives, in send.
func TestEveryReplyIsDescribed(t *testing.T) {
	d := openDocument(t)
	s := startService(t, newTestFolder(t))
	ice := s.addSite("ice", map[string]string{
		"hugo.yaml":                       "baseURL: https://ice.test/\ntitle: Ice\ntaxonomies: {flavour: flavours, mood: moods}\n",
		"content/ice/cream.md":            "---\ntitle: Cream\ndate: 2023-10-11T22:58:57Z\nlastmod: 2024-01-02\ndescription: Cold\nflavours: [Mint]\nrating: 5\nnested: {a: [1, null]}\n---\nText.\n",
		"content/bare.md":                 "No front matter.\n",
		"content/data.md":                 "+++\ntitle = \"Data\"\ndraft = true\n+++\n",
		"content/json.md":                 "{\"title\": \"JSON\"}\n",
		"content/flavours/mint/index.md":  "---\ntitle: Inside\n---\n",
		"content/flavours/lime/_index.md": "---\ntitle: Fresh Lime\n---\n",
		"content/broken.md":               "---\ntitle: [\n---\n",
	})
	s.addSite("empty", map[string]string{"hugo.yaml": "disableKinds: [taxonomy, term]\n"})
	p := s.pair(s.newCode(), extension)
	other := p.pair(p.newCode(), "moz-extension://other")
	p.send("GET", basePath+"/openapi.yaml", "")
	p.send("GET", basePath+"/identity?pairing="+p.id+"&challenge="+challenge, "")
	p.do("DELETE", "/pairings/"+other.id)
	p.do("POST", "/pairing-codes")
	for _, path := range []string{"/pairings", "/sites"} {
		p.do("GET", path)
	}
	for _, site := range []string{"empty", "ice"} {
		if r := p.waitFor(site, ready); r.json["revision"] == nil {
			t.Errorf("%s is ready, but not whole: %s", site, r.text)
		}
		for _, path := range []string{"/version", "/taxonomies", "/types", "/sections", "/pages", "/terms"} {
			for _, item := range p.do("GET", "/sites/"+site+path).items() {
				if id, ok := item.(object)["id"].(float64); ok {
					p.do("GET", "/sites/"+site+path+"/"+strconv.Itoa(int(id)))
				}
			}
		}
	}
	testgit.New(t, ice).Commit(time.Hour)
	page := p.with("POST", "/sites/ice/pages", `{"section": "ice", "fields": {"title": "New", "date": "2024-05-06"}, "terms": {"moods": ["Calm"]}}`)
	path := strings.TrimPrefix(page.Header.Get("Location"), basePath)
	page = p.with("PATCH", path, `{"fields": {"rating": 3}, "terms": {"flavours": ["Mint"]}, "archived": true, "body": "Text."}`, "If-Match", page.Header.Get("ETag"))
	added := p.with("PUT", path+"/files/a%2Fb.bin", "\x00\xff", "If-None-Match", "*")
	p.with("PUT", path+"/files/a%2Fb.bin", "new", "If-Match", added.Header.Get("ETag"))
	p.do("GET", path+"/files")
	file := p.do("GET", path+"/files/a%2Fb.bin")
	p.with("DELETE", path+"/files/a%2Fb.bin", "", "If-Match", file.Header.Get("ETag"))
	p.with("DELETE", path, "", "If-Match", page.Header.Get("ETag"))
	p.draft("PUT", 1, `{"fields": {"title": "New"}, "terms": {"moods": ["Cold"]}, "archived": true, "body": "New.\n"}`)
	p.draft("GET", 1, "")
	p.draft("DELETE", 1, "")
	planned := p.with("POST", "/sites/ice/plans", `{"kind": "edit_pages", "pages": {"filter": {"section": "ice"}}, "set": {"rating": null, "stars": [1, {"a": null}]}, "unset": ["nested"], "redirects": false}`)
	planned = p.with("GET", strings.TrimPrefix(planned.Header.Get("Location"), basePath), "")
	p.with("POST", "/sites/ice/changes", fmt.Sprintf(`{"plan": %q}`, planned.json["id"]))
	if keys := planned.json["files"].(object)["items"].([]any)[0].(object)["keys"].([]any); fmt.Sprint(keys) !=
		`[map[after:<nil> before:5 key:rating] map[before:map[a:[1 <nil>]] key:nested] map[after:[1 map[a:<nil>]] key:stars]]` {
		t.Errorf("the keys are %v", keys)
	}
	p.do("GET", "/sites/ice/changes")
	p.do("POST", "/sites/ice/check-links")
	p.do("GET", "/sites/ice/dead-links")
	s.confirm = func(context.Context, string) error { return nil }
	staging := p.do("GET", "/sites/empty/staging")
	p.with("PUT", "/sites/empty/staging", `{"url": "https://staging.ice.test", "repository": "/nowhere/at/all.git"}`, "If-Match", staging.Header.Get("ETag"))
	p.with("POST", "/sites/empty/staging", `{}`)
	p.do("POST", "/sites/ice/check-staging")
	remote := testgit.NewBare(t)
	repo := testgit.New(t, ice)
	repo.Git("remote", "add", "origin", remote.Dir)
	repo.Git("push", "-q", "origin", "main")
	looked := p.do("POST", "/sites/ice/check-remote")
	p.with("POST", "/sites/ice/pull", fmt.Sprintf(`{"to": %q}`, looked.json["to"]))
	p.with("PUT", "/sites/ice/backup", `{"enabled": true}`, "If-Match", p.do("GET", "/sites/ice/backup").Header.Get("ETag"))
	// That makes a backup, and the next one has to have the change.
	for p.do("GET", "/sites/ice/backup").json["running"] == true {
		time.Sleep(20 * time.Millisecond)
	}
	repo.Write("content/bare.md", "Changed.\n")
	p.do("POST", "/sites/ice/backups")
	snapshot := "/sites/ice/backups/" + p.do("GET", "/sites/ice/backups").items()[0].(object)["id"].(string)
	p.do("GET", snapshot)
	p.do("GET", snapshot+"/files/content%2Fbare.md")
	p.with("POST", snapshot+"/restore", fmt.Sprintf(`{"files": [{"path": "content/bare.md", "version": %q}]}`, sitefiles.VersionOf([]byte("Changed.\n"))))
	p.do("POST", "/sites/ice/check-backups")
	repo.Git("remote", "remove", "origin")
	// There is a file that Hugo cannot read, so nothing is published.
	publication := p.publish("{}")
	p.do("GET", "/sites/ice/publications/"+publication.json["id"].(string))
	// Hugo cannot read the other site, because of its broken file.
	p.waitForURLs("empty")
	p.do("GET", "/sites/empty/source?url=http://localhost/")
	if r := p.do("POST", "/sites/ice/load"); len(r.json["problems"].([]any)) != 1 {
		t.Errorf("the broken file is not in %s", r.text)
	}
	// A picture of an earlier run, as not every computer has a browser to make one.
	pictures := filepath.Join(string(s.folder.Dir()), string(thumbnailsDir), "ice")
	err := os.MkdirAll(pictures, 0o700)
	for name, text := range map[string]string{"picture.png": "picture", "thumbnail.json": `{"version": "1"}`} {
		err = errors.Join(err, os.WriteFile(filepath.Join(pictures, name), []byte(text), 0o600))
	}
	if err != nil {
		t.Fatal(err)
	}
	p.do("GET", "/sites/ice/thumbnail")
	p.with("PATCH", "/sites/ice", `{"archived":false}`)
	p.do("GET", "/display")
	p.with("PATCH", "/display", `{}`)
	for _, o := range d.operations() {
		if !s.answered[o.name()] {
			t.Errorf("no good reply to %s was checked", o.name())
		}
	}
}

// TestDocumentedParameters tries the values and limits that the document
// gives, and compares its defaults.
func TestDocumentedParameters(t *testing.T) {
	d := openDocument(t)
	p := newClient(t)
	for _, name := range []string{"pages", "terms"} {
		path := "/sites/ice/" + name
		o, _ := d.find(http.MethodGet, basePath+path)
		for name, parameter := range o.in("query") {
			schema := d.at(parameter, "schema")
			good, _ := schema["enum"].([]any)
			for _, value := range good {
				p.want(p.do("GET", fmt.Sprintf("%s?%s=%v", path, name, value)), 200, "")
			}
			if least, ok := schema["minimum"].(int); ok {
				most := schema["maximum"].(int)
				for _, value := range []int{least, most} {
					p.want(p.do("GET", fmt.Sprintf("%s?%s=%d", path, name, value)), 200, "")
				}
				for _, value := range []int{least - 1, most + 1} {
					p.want(p.do("GET", fmt.Sprintf("%s?%s=%d", path, name, value)), 400, CodeBadRequest)
				}
			}
			if name == paramSort {
				details, _ := p.do("GET", path+"?sort=nothing").json["details"].(object)
				allowed, _ := details["allowed"].([]any)
				if len(allowed) == 0 || len(good) != 2*len(allowed) {
					t.Errorf("%s can be sorted by %v, and the document has %v", path, allowed, good)
				}
			}
		}
		usual := map[string]any{paramSort: defaultPageSort, paramLimit: defaultLimit, paramOffset: 0}
		if name == "terms" {
			usual[paramSort] = defaultTermSort
		}
		for name, value := range usual {
			if got := d.at(o.in("query")[name], "schema")["default"]; got != value {
				t.Errorf("%s: the default of %s is %v in the document, and %v in the service", path, name, got, value)
			}
		}
	}
}
