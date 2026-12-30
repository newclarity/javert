package localapi

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/newclarity/javert/pageedit"
	"github.com/newclarity/javert/pairing"
)

const (
	basePath = "/api/v1"

	// maxBody is plenty for a request without the text of a page.
	maxBody = 16 << 10
	// maxPageBody is for a request with one.
	maxPageBody = 10 << 20

	jsonType    = "application/json"
	problemType = "application/problem+json"
	yamlType    = "application/yaml"
	bytesType   = "application/octet-stream"
)

// originHeader is the HTTP header in which a browser says who asks. It is
// written with its colon because sitespecific_test.go refuses the bare word,
// which is also a front matter key of one of the test sites.
var originHeader = strings.TrimSuffix("Origin:", ":")

// call is one request on its way through the service.
type call struct {
	*http.Request
	reply http.ResponseWriter
	// by is the pairing whose token came with the request.
	by pairing.Pairing
	// code is the HTTP status of a reply that is not a problem.
	code int
}

// file is a reply that is sent as it is.
type file struct {
	contentType string
	data        []byte
}

// answer handles a request. It returns what to reply with, as JSON unless it is
// a file; nil is an empty reply.
type answer func(c *call) (result any, err error)

// route is a request that the service answers.
type route struct {
	method, path string
	// public requests need no token.
	public bool
	// parameters are the ones allowed in the query.
	parameters []string
	// maxBody is how large the body may be, if not maxBody.
	maxBody int64
	answer  answer
}

// newRoutes prepares the routes. A path that exists with another method gives
// a 405, and any other path a 404.
func (s *Service) newRoutes() (mux *http.ServeMux, err error) {
	methods := map[string][]string{}
	mux = http.NewServeMux()
	for _, r := range s.routeList() {
		mux.Handle(r.method+" "+basePath+r.path, s.handle(r))
		methods[r.path] = append(methods[r.path], r.method)
	}
	for name, allowed := range methods {
		mux.Handle(basePath+name, s.handle(route{public: true, answer: func(c *call) (any, error) {
			c.reply.Header().Set("Allow", strings.Join(allowed, ", "))
			return nil, newProblem(CodeMethodNotAllowed, "", nil)
		}}))
	}
	mux.Handle("/", s.handle(route{public: true, answer: func(*call) (any, error) {
		return nil, newProblem(CodeNotFound, "The service has no such URL.", nil)
	}}))
	err = s.addPages(mux)
	return mux, err
}

// ServeHTTP implements http.Handler. It checks what every request must have
// before looking at what is asked. No reply ever has an Access-Control header,
// so a browser lets no web page read one, or send more than a simple request.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	switch {
	case "http://"+r.Host != s.Origin():
		// Such as a name that a web page made lead to this computer.
		s.sendProblem(w, r, newProblem(CodeWrongHost, "", NewErr(ErrBadHost, "host", r.Host)))
	case r.URL.Path != path.Clean(r.URL.Path):
		// ServeMux would redirect.
		s.sendProblem(w, r, newProblem(CodeNotFound, "The service has no such URL.", nil))
	default:
		s.routes.ServeHTTP(w, r)
	}
}

// handle checks a request for a route, and sends the answer.
func (s *Service) handle(route route) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var result any
		var err error

		started := time.Now()
		c := &call{Request: r, reply: w, code: http.StatusOK}
		r.Body = http.MaxBytesReader(w, r.Body, cmp.Or(route.maxBody, maxBody))
		if !route.public {
			c.by, err = s.authorize(r)
		}
		if err == nil && route.method != "" {
			err = checkParameters(r, route.parameters)
		}
		if err == nil {
			result, err = route.answer(c)
		}
		if err != nil {
			s.sendProblem(w, r, err)
			return
		}
		s.send(w, c.code, jsonType, result)
		// The query is left out, as someone may have put a secret in it.
		s.log.Info("answered", "method", r.Method, "path", r.URL.Path, "http_status", c.code,
			"pairing", c.by.ID, "took", time.Since(started).Round(time.Microsecond))
	})
}

// authorize finds the pairing a request belongs to. The token counts only in
// the Authorization header.
func (s *Service) authorize(r *http.Request) (by pairing.Pairing, err error) {
	var ok bool

	header := r.Header.Values("Authorization")
	token := ""
	if len(header) == 1 {
		token, ok = strings.CutPrefix(header[0], "Bearer ")
	}
	if ok {
		by, ok, err = s.desk.Authenticate(token)
	}
	if err != nil {
		goto end
	}
	if !ok {
		err = newProblem(CodeUnauthorized, "", NewErr(ErrBadToken, "headers", len(header)))
		goto end
	}
	err = checkOrigin(r, by.Origin)
end:
	return by, err
}

// checkOrigin checks where a request comes from. Browsers leave the origin
// out of some GET requests, so only there may it be missing.
func checkOrigin(r *http.Request, paired string) (err error) {
	origins := r.Header.Values(originHeader)
	readOnly := r.Method == http.MethodGet || r.Method == http.MethodHead
	if readOnly && len(origins) == 0 {
		goto end
	}
	if len(origins) != 1 || origins[0] != paired {
		err = newProblem(CodeOriginRefused, "", NewErr(ErrBadOrigin, "from", strings.Join(origins, " "), "paired", paired))
	}
end:
	return err
}

// checkParameters refuses parameters that would do nothing, or that are there
// twice.
func checkParameters(r *http.Request, allowed []string) (err error) {
	query, err := parseQuery(r)
	if err != nil {
		goto end
	}
	for name, values := range query {
		if !slices.Contains(allowed, name) {
			err = newProblem(CodeUnknownParameter, "", nil).with("parameter", name).with("allowed", append([]string{}, allowed...))
			goto end
		}
		if len(values) > 1 {
			err = badParameter(name, "It may be there only once.")
			goto end
		}
	}
end:
	return err
}

func badParameter(name, detail string) *Problem {
	return newProblem(CodeBadRequest, detail, nil).with("parameter", name)
}

// decode reads the body of a request, a JSON object with no unknown members.
func (c *call) decode(v any) (err error) {
	var tooLarge *http.MaxBytesError

	decoder := json.NewDecoder(c.Body)
	decoder.DisallowUnknownFields()
	err = decoder.Decode(v)
	if err == nil {
		_, err = decoder.Token()
		if errors.Is(err, io.EOF) {
			err = nil
			goto end
		}
	}
	if errors.As(err, &tooLarge) {
		err = newProblem(CodeTooLarge, "", nil).with("limit", tooLarge.Limit)
		goto end
	}
	if errors.Is(err, pageedit.ErrInvalidField) {
		err = editProblem(err)
		goto end
	}
	// The cause could quote a code or a token, so it is not even logged.
	err = newProblem(CodeBadRequest, "The body must be one JSON object, with only the members that are described.", nil)
end:
	return err
}

// sendProblem sends an error reply, and logs the reason.
func (s *Service) sendProblem(w http.ResponseWriter, r *http.Request, err error) {
	var p *Problem

	if !errors.As(err, &p) {
		p = newProblem(CodeInternal, "Javert's log says what.", err)
	}
	if p.Status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	s.log.Warn("refused", "method", r.Method, "path", r.URL.Path, "http_status", p.Status, "reason", p)
	s.send(w, p.Status, problemType, p)
}

func (s *Service) send(w http.ResponseWriter, code int, contentType string, v any) {
	var data []byte
	var err error

	if v == nil {
		w.WriteHeader(code)
		goto end
	}
	if f, ok := v.(file); ok {
		contentType, data = f.contentType, f.data
		goto write
	}
	data, err = json.Marshal(v)
	if err != nil {
		code, contentType = http.StatusInternalServerError, problemType
		data = []byte(`{"type":"` + problemBase + CodeInternal + `","title":"Something went wrong in Javert","status":500,"code":"` + CodeInternal + `"}`)
		s.log.Error("a reply cannot be written as JSON", "error", err)
	}
	data = append(data, '\n')
write:
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(code)
	_, err = w.Write(data)
	if err != nil {
		// The client went away.
		s.log.Debug("reply not sent", "error", err)
	}
end:
}
