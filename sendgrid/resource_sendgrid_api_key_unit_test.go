package sendgrid

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

func setupAPIKeyMockServer(handler http.Handler) (*httptest.Server, *Config) {
	server := httptest.NewServer(handler)
	config := &Config{
		APIKey: "test-api-key",
		Host:   server.URL,
	}
	return server, config
}

func TestAPIKeyRead_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api_keys/123", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"name":"test","api_key_id":"123","scopes":["mail.send"]}`))
	})

	server, config := setupAPIKeyMockServer(mux)
	defer server.Close()

	r := resourceSendgridAPIKey()
	d := r.TestResourceData()
	d.SetId("123")

	diags := resourceSendgridAPIKeyRead(context.Background(), d, config)

	if diags.HasError() {
		t.Fatalf("Read() returned unexpected error: %v", diags)
	}
	if d.Get("name") != "test" {
		t.Errorf("Read() name = %v, want %q", d.Get("name"), "test")
	}
	scopes := d.Get("scopes").(*schema.Set)
	if scopes.Len() != 1 || !scopes.Contains("mail.send") {
		t.Errorf("Read() scopes = %v, want [mail.send]", scopes.List())
	}
}

// serverManagedKeyJSON is what SendGrid returns for a key created with
// scopes = ["mail.send"]: the three scopes it attaches itself plus the one
// this provider appends on every write.
const serverManagedKeyJSON = `{"name":"test","api_key_id":"123","scopes":["mail.send","2fa_required","sender_verification_legacy","sender_verification_eligible"]}`

func apiKeyReadWithPriorScopes(t *testing.T, prior []interface{}) *schema.Set {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("/api_keys/123", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(serverManagedKeyJSON))
	})

	server, config := setupAPIKeyMockServer(mux)
	defer server.Close()

	r := resourceSendgridAPIKey()
	d := r.TestResourceData()
	d.SetId("123")
	if prior != nil {
		_ = d.Set("scopes", prior)
	}

	if diags := resourceSendgridAPIKeyRead(context.Background(), d, config); diags.HasError() {
		t.Fatalf("Read() returned unexpected error: %v", diags)
	}

	return d.Get("scopes").(*schema.Set)
}

func TestAPIKeyRead_DropsServerManagedScopes(t *testing.T) {
	scopes := apiKeyReadWithPriorScopes(t, []interface{}{"mail.send"})

	if scopes.Len() != 1 || !scopes.Contains("mail.send") {
		t.Errorf("Read() scopes = %v, want [mail.send]", scopes.List())
	}
}

func TestAPIKeyRead_KeepsDeclaredSenderVerificationEligible(t *testing.T) {
	scopes := apiKeyReadWithPriorScopes(t, []interface{}{"mail.send", "sender_verification_eligible"})

	if scopes.Len() != 2 || !scopes.Contains("mail.send") || !scopes.Contains("sender_verification_eligible") {
		t.Errorf("Read() scopes = %v, want [mail.send sender_verification_eligible]", scopes.List())
	}
}

// A configuration written around the old drift lists every scope SendGrid
// returns. It must converge too, not re-plan the automatic scopes forever.
func TestAPIKeyRead_KeepsDeclaredAutomaticScopes(t *testing.T) {
	scopes := apiKeyReadWithPriorScopes(t, []interface{}{
		"mail.send", "2fa_required", "sender_verification_legacy", "sender_verification_eligible",
	})

	want := []string{"mail.send", "2fa_required", "sender_verification_legacy", "sender_verification_eligible"}
	if scopes.Len() != len(want) {
		t.Errorf("Read() scopes = %v, want %v", scopes.List(), want)
	}
	for _, scope := range want {
		if !scopes.Contains(scope) {
			t.Errorf("Read() scopes = %v, missing %s", scopes.List(), scope)
		}
	}
}

func TestAPIKeyRead_ImportDropsUndeclaredScopes(t *testing.T) {
	scopes := apiKeyReadWithPriorScopes(t, nil)

	if scopes.Len() != 1 || !scopes.Contains("mail.send") {
		t.Errorf("Read() scopes = %v, want [mail.send]", scopes.List())
	}
}

func TestAPIKeyUpdate_SendsOnlyConfiguredScopesPlusEligible(t *testing.T) {
	var sent struct {
		Name   string   `json:"name"`
		Scopes []string `json:"scopes"`
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api_keys/123", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPut {
			if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
				t.Errorf("decode PUT body: %v", err)
			}
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(serverManagedKeyJSON))
	})

	server, config := setupAPIKeyMockServer(mux)
	defer server.Close()

	// TestResourceDataRaw builds a diff from the raw config, so HasChange sees
	// the scopes change the way it does on a real apply.
	r := resourceSendgridAPIKey()
	d := schema.TestResourceDataRaw(t, r.Schema, map[string]interface{}{
		"name":   "test",
		"scopes": []interface{}{"mail.send"},
	})
	d.SetId("123")

	if diags := resourceSendgridAPIKeyUpdate(context.Background(), d, config); diags.HasError() {
		t.Fatalf("Update() returned unexpected error: %v", diags)
	}

	want := []string{"mail.send", "sender_verification_eligible"}
	if !reflect.DeepEqual(sent.Scopes, want) {
		t.Errorf("Update() sent scopes = %v, want %v", sent.Scopes, want)
	}

	scopes := d.Get("scopes").(*schema.Set)
	if scopes.Len() != 1 || !scopes.Contains("mail.send") {
		t.Errorf("state after Update() scopes = %v, want [mail.send]", scopes.List())
	}
}

func TestAPIKeyWriteScopes(t *testing.T) {
	tests := []struct {
		name  string
		input []interface{}
		want  []string
	}{
		{"adds eligible", []interface{}{"mail.send"}, []string{"mail.send", "sender_verification_eligible"}},
		{"does not duplicate eligible", []interface{}{"sender_verification_eligible"}, []string{"sender_verification_eligible"}},
		{"empty", []interface{}{}, []string{"sender_verification_eligible"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := apiKeyWriteScopes(schema.NewSet(schema.HashString, tt.input))
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("apiKeyWriteScopes() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestAPIKeyRead_NotFound(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api_keys/missing", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errors":[{"message":"not found"}]}`))
	})

	server, config := setupAPIKeyMockServer(mux)
	defer server.Close()

	r := resourceSendgridAPIKey()
	d := r.TestResourceData()
	d.SetId("missing")

	diags := resourceSendgridAPIKeyRead(context.Background(), d, config)

	if diags.HasError() {
		t.Fatalf("Read() should not return error for 404, got: %v", diags)
	}
	if d.Id() != "" {
		t.Errorf("Read() should clear ID on 404, got: %s", d.Id())
	}
}

func TestAPIKeyRead_ServerError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api_keys/error", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"errors":[{"message":"server error"}]}`))
	})

	server, config := setupAPIKeyMockServer(mux)
	defer server.Close()

	r := resourceSendgridAPIKey()
	d := r.TestResourceData()
	d.SetId("error")

	diags := resourceSendgridAPIKeyRead(context.Background(), d, config)

	if !diags.HasError() {
		t.Fatal("Read() expected error for 500, got nil")
	}
	if d.Id() == "" {
		t.Error("Read() should NOT clear ID on non-404 error")
	}
}

func TestAPIKeyResourceSchema(t *testing.T) {
	r := resourceSendgridAPIKey()

	tests := []struct {
		field    string
		required bool
		optional bool
		forceNew bool
	}{
		{"name", true, false, false},
		{"scopes", false, true, false},
		{"sub_user_on_behalf_of", false, true, false},
	}

	for _, tt := range tests {
		t.Run(tt.field, func(t *testing.T) {
			s, ok := r.Schema[tt.field]
			if !ok {
				t.Fatalf("schema missing field %q", tt.field)
			}
			if s.Required != tt.required {
				t.Errorf("%s Required = %v, want %v", tt.field, s.Required, tt.required)
			}
			if s.Optional != tt.optional {
				t.Errorf("%s Optional = %v, want %v", tt.field, s.Optional, tt.optional)
			}
			if s.ForceNew != tt.forceNew {
				t.Errorf("%s ForceNew = %v, want %v", tt.field, s.ForceNew, tt.forceNew)
			}
		})
	}

	if r.Importer == nil {
		t.Error("resource should have an Importer configured")
	}
}
