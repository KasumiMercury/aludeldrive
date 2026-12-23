package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	"github.com/KasumiMercury/aludeldrive/server/internal/store"
)

type sessionKey struct{}

func SessionFromContext(ctx context.Context) (store.Session, bool) {
	s, ok := ctx.Value(sessionKey{}).(store.Session)

	return s, ok
}

func Require(st store.Store, next http.Handler, publicPaths ...string) http.Handler {
	errs := connecthttp.NewErrorWriter()

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if slices.Contains(publicPaths, r.URL.Path) {
			next.ServeHTTP(w, r)

			return
		}

		session, err := authenticate(st, r)
		if err != nil {
			if connect.CodeOf(err) == connect.CodeUnauthenticated {
				w.Header().Set("WWW-Authenticate", "Bearer")
			}

			if err := errs.Write(w, r, err); err != nil {
				slog.WarnContext(r.Context(), "write auth error", "error", err)
			}

			return
		}

		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey{}, session)))
	})
}

func authenticate(st store.Store, r *http.Request) (store.Session, error) {
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") || token == "" {
		return store.Session{}, connect.NewError(connect.CodeUnauthenticated, "missing access token")
	}

	session, err := st.FindSession(r.Context(), store.HashToken(token), time.Now())
	if errors.Is(err, store.ErrNotFound) {
		return store.Session{}, connect.NewError(connect.CodeUnauthenticated, "invalid access token")
	}

	if err != nil {
		slog.ErrorContext(r.Context(), "authenticate", "error", err)

		return store.Session{}, connect.NewError(connect.CodeInternal, "could not verify the access token")
	}

	return session, nil
}
