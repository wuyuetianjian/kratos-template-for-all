package server

import (
	"net/http"
	"strings"

	khttp "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/service"
)

func limitAuthorizationBody(auth *service.AuthorizationService) khttp.FilterFunc {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if (r.Method == http.MethodPost || r.Method == http.MethodPut) &&
				strings.HasPrefix(r.URL.Path, "/v1/ai/authorization/") {
				r.Body = http.MaxBytesReader(w, r.Body, auth.RequestBodyLimit())
			}
			next.ServeHTTP(w, r)
		})
	}
}
