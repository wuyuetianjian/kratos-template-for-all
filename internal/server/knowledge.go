package server

import (
	"net/http"
	"strings"

	khttp "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/service"
)

func knowledgeHTTP(svc *service.KnowledgeService) khttp.FilterFunc {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path := r.URL.Path
			if r.Method == http.MethodPut && path == "/v1/ai/settings" {
				r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
			}
			if (r.Method == http.MethodPost || r.Method == http.MethodPut) && strings.HasPrefix(path, "/v1/knowledge/") {
				r.Body = http.MaxBytesReader(w, r.Body, svc.RequestBodyLimit())
				if path == "/v1/knowledge/ingestions" || path == "/v1/knowledge/ingestions/batch" {
					w = acceptedResponse{w}
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

type acceptedResponse struct{ http.ResponseWriter }

func (w acceptedResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w acceptedResponse) WriteHeader(status int) {
	if status == http.StatusOK {
		status = http.StatusAccepted
	}
	w.ResponseWriter.WriteHeader(status)
}
