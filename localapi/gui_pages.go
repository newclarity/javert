package localapi

import (
	"net/http"

	"github.com/newclarity/javert/webui"
)

// addPages adds the service's own pages. They hold nothing about the user, so
// they need no token; the page asks for one with the code in its URL.
func (s *Service) addPages(mux *http.ServeMux) (err error) {
	var files []webui.File

	files, err = webui.Files()
	if err != nil {
		goto end
	}
	for _, f := range files {
		pattern := f.Path
		if pattern == "/" {
			// Only this URL, not all that start with it.
			pattern = "/{$}"
		}
		mux.Handle(http.MethodGet+" "+pattern, s.page(f))
	}
end:
	return err
}

func (s *Service) page(f webui.File) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Security-Policy", webui.Policy)
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("Referrer-Policy", "no-referrer")
		s.send(w, http.StatusOK, "", file{contentType: f.ContentType, data: f.Data})
	})
}
