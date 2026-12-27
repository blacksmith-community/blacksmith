package broker_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"blacksmith/internal/broker"

	osbapibroker "github.com/fivetwenty-io/osbapi/v2/pkg/broker"
	"github.com/fivetwenty-io/osbapi/v2/pkg/osbapi"
)

// TestCatalogVersionHeader checks that the broker API fills in a missing
// X-Broker-API-Version header, which the OSB library would answer with a
// 400, and still lets the library refuse a version that is too old.
func TestCatalogVersionHeader(t *testing.T) {
	t.Parallel()

	api := broker.API{
		Username: installUser, Password: installPassword,
		Internal: broker.NullHandler{}, WebRoot: broker.NullHandler{},
		Primary: osbapibroker.NewHandler(&broker.Broker{}),
	}

	for _, test := range []struct {
		name, version string
		want          int
	}{
		{"missing", "", http.StatusOK},
		{"current", "2.17", http.StatusOK},
		{"too old", "1.0", http.StatusPreconditionFailed},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, catalogPath, nil)
			request.SetBasicAuth(installUser, installPassword)

			if test.version != "" {
				request.Header.Set(osbapi.HeaderAPIVersion, test.version)
			}

			recorder := httptest.NewRecorder()
			api.ServeHTTP(recorder, request)

			if recorder.Code != test.want {
				t.Fatalf("status %d, want %d: %s", recorder.Code, test.want, recorder.Body.String())
			}
		})
	}
}
