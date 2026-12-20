package sendgrid

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	sendgrid "github.com/arslanbekov/terraform-provider-sendgrid/sdk"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

func setupTeammateMockServer(handler http.Handler) (*httptest.Server, *Config) {
	server := httptest.NewServer(handler)
	config := &Config{
		APIKey: "test-api-key",
		Host:   server.URL,
	}
	return server, config
}

func TestTeammateRead_Success(t *testing.T) {
	mux := http.NewServeMux()

	// Mock GET /teammates?limit=10000 — returns list with matching email/username
	mux.HandleFunc("/teammates", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		query := r.URL.RawQuery

		// GET /teammates?limit=10000 — email lookup
		if path == "/teammates" && strings.Contains(query, "limit=10000") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"result":[{"username":"jdoe","email":"jdoe@example.com","first_name":"John","last_name":"Doe"}]}`))
			return
		}

		http.NotFound(w, r)
	})

	// Mock GET /teammates/jdoe — returns full user
	mux.HandleFunc("/teammates/jdoe", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{
			"username":"jdoe",
			"email":"jdoe@example.com",
			"first_name":"John",
			"last_name":"Doe",
			"scopes":["mail.send","templates.read"],
			"is_admin":false,
			"user_type":"teammate"
		}`))
	})

	server, config := setupTeammateMockServer(mux)
	defer server.Close()

	r := resourceSendgridTeammate()
	d := r.TestResourceData()
	d.SetId("jdoe@example.com")

	diags := resourceSendgridTeammateRead(context.Background(), d, config)

	if diags.HasError() {
		t.Fatalf("Read() returned unexpected error: %v", diags)
	}
	if d.Get("email") != "jdoe@example.com" {
		t.Errorf("Read() email = %v, want %q", d.Get("email"), "jdoe@example.com")
	}
	if d.Get("username") != "jdoe" {
		t.Errorf("Read() username = %v, want %q", d.Get("username"), "jdoe")
	}
	if d.Get("first_name") != "John" {
		t.Errorf("Read() first_name = %v, want %q", d.Get("first_name"), "John")
	}
	if d.Get("last_name") != "Doe" {
		t.Errorf("Read() last_name = %v, want %q", d.Get("last_name"), "Doe")
	}
	if d.Get("is_admin") != false {
		t.Errorf("Read() is_admin = %v, want false", d.Get("is_admin"))
	}
	if d.Get("user_status") != "active" {
		t.Errorf("Read() user_status = %v, want %q", d.Get("user_status"), "active")
	}

	scopes := d.Get("scopes").(*schema.Set)
	if scopes.Len() != 2 {
		t.Errorf("Read() scopes length = %d, want 2", scopes.Len())
	}
}

func TestTeammateRead_NotFound(t *testing.T) {
	mux := http.NewServeMux()

	// Mock GET /teammates?limit=10000 — no matching email
	mux.HandleFunc("/teammates", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		query := r.URL.RawQuery

		if path == "/teammates" && strings.Contains(query, "limit=10000") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"result":[]}`))
			return
		}

		http.NotFound(w, r)
	})

	// Mock GET /teammates/pending?limit=10000 — no pending either
	mux.HandleFunc("/teammates/pending", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"result":[]}`))
	})

	server, config := setupTeammateMockServer(mux)
	defer server.Close()

	r := resourceSendgridTeammate()
	d := r.TestResourceData()
	d.SetId("missing@example.com")

	diags := resourceSendgridTeammateRead(context.Background(), d, config)

	if diags.HasError() {
		t.Fatalf("Read() should not return error for 404, got: %v", diags)
	}
	if d.Id() != "" {
		t.Errorf("Read() should clear ID on 404, got: %s", d.Id())
	}
}

func TestTeammateRead_SubuserAccess(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/teammates", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.RawQuery, "limit=10000") {
			_, _ = w.Write([]byte(`{"result":[{"username":"jdoe","email":"jdoe@example.com"}]}`))
			return
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("/teammates/jdoe", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"username":"jdoe","email":"jdoe@example.com","is_admin":false,"is_sso":true,"user_type":"teammate"}`))
	})
	mux.HandleFunc("/teammates/jdoe/subuser_access", func(w http.ResponseWriter, r *http.Request) {
		// restricted entry echoes an automatic scope (must be stripped); full entry
		// echoes scopes that don't apply (must be dropped) — both would otherwise
		// produce a perpetual diff.
		_, _ = w.Write([]byte(`{
			"has_restricted_subuser_access": true,
			"subuser_access": [
				{"id": 111, "permission_type": "restricted", "scopes": ["mail.send", "2fa_required"]},
				{"id": 222, "permission_type": "admin", "scopes": ["mail.send"]}
			]
		}`))
	})
	server, config := setupTeammateMockServer(mux)
	defer server.Close()

	r := resourceSendgridTeammate()
	d := r.TestResourceData()
	d.SetId("jdoe@example.com")
	_ = d.Set("is_sso", true)

	if diags := resourceSendgridTeammateRead(context.Background(), d, config); diags.HasError() {
		t.Fatalf("Read() unexpected error: %v", diags)
	}

	access := d.Get("subuser_access").(*schema.Set).List()
	if len(access) != 2 {
		t.Fatalf("subuser_access length = %d, want 2", len(access))
	}
	byID := map[int]map[string]interface{}{}
	for _, a := range access {
		m := a.(map[string]interface{})
		byID[m["id"].(int)] = m
	}

	rScopes := byID[111]["scopes"].(*schema.Set)
	if rScopes.Len() != 1 || !rScopes.Contains("mail.send") {
		t.Errorf("restricted scopes = %v, want [mail.send] (automatic scope stripped)", rScopes.List())
	}
	if aScopes := byID[222]["scopes"].(*schema.Set); aScopes.Len() != 0 {
		t.Errorf("admin entry scopes = %v, want empty (dropped)", aScopes.List())
	}
}

func TestTeammateRead_SubuserAccessErrorPropagates(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/teammates", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"result":[{"username":"jdoe","email":"jdoe@example.com"}]}`))
	})
	mux.HandleFunc("/teammates/jdoe", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"username":"jdoe","email":"jdoe@example.com","is_admin":false,"is_sso":true,"user_type":"teammate"}`))
	})
	mux.HandleFunc("/teammates/jdoe/subuser_access", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"errors":[{"message":"boom"}]}`))
	})
	server, config := setupTeammateMockServer(mux)
	defer server.Close()

	r := resourceSendgridTeammate()
	d := r.TestResourceData()
	d.SetId("jdoe@example.com")
	_ = d.Set("is_sso", true)

	if diags := resourceSendgridTeammateRead(context.Background(), d, config); !diags.HasError() {
		t.Fatal("expected Read() to surface the 5xx from subuser_access rather than masking it")
	}
}

func TestFlattenSubuserAccess(t *testing.T) {
	in := []sendgrid.SubuserAccessRead{
		{ID: 1, PermissionType: "restricted", Scopes: []string{"mail.send", "2fa_exempt"}},
		{ID: 2, PermissionType: "admin", Scopes: []string{"mail.send"}},
	}
	out := flattenSubuserAccess(in)
	if len(out) != 2 {
		t.Fatalf("len = %d, want 2", len(out))
	}
	if got := out[0]["scopes"].([]string); len(got) != 1 || got[0] != "mail.send" {
		t.Errorf("restricted scopes = %v, want [mail.send]", got)
	}
	if got := out[1]["scopes"].([]string); len(got) != 0 {
		t.Errorf("admin scopes = %v, want empty", got)
	}
}

// TestTeammateSubuserAccessComputedNoDiff locks in the Optional+Computed behaviour:
// when the prior state carries subuser_access (as Read populates it from the API) but
// the config manages no block, the plan must be empty rather than wanting to remove it.
func TestTeammateSubuserAccessComputedNoDiff(t *testing.T) {
	r := resourceSendgridTeammate()

	// Prior state: API returned one restricted subuser block (built through the
	// resource schema so the TypeSet hashing matches the real Set function).
	prior := r.Data(nil)
	prior.SetId("jdoe@example.com")
	_ = prior.Set("email", "jdoe@example.com")
	_ = prior.Set("is_sso", true)
	_ = prior.Set("is_admin", false)
	_ = prior.Set("scopes", []string{"user.profile.read"})
	_ = prior.Set("subuser_access", []map[string]interface{}{
		{"id": 111, "permission_type": "restricted", "scopes": []string{"mail.send"}},
	})
	state := prior.State()

	// Config manages no subuser_access block.
	config := terraform.NewResourceConfigRaw(map[string]interface{}{
		"email":    "jdoe@example.com",
		"is_sso":   true,
		"is_admin": false,
	})

	diff, err := r.Diff(context.Background(), state, config, nil)
	if err != nil {
		t.Fatalf("Diff() unexpected error: %v", err)
	}
	if diff != nil && !diff.Empty() {
		t.Errorf("expected empty plan for unmanaged subuser_access (Computed), got diff: %#v", diff.Attributes)
	}
}

// SendGrid refuses every root-scope write for a teammate with restricted
// subuser access, so a plan that sets or changes scopes for one can never be
// applied. CustomizeDiff must fail such a plan - on update and on create, where
// an explicit "scopes = []" would otherwise collide with the placeholder the
// create injects - and must leave an unchanged value alone.
func TestTeammateScopesRejectedWithSubuserAccess(t *testing.T) {
	r := resourceSendgridTeammate()

	prior := r.Data(nil)
	prior.SetId("jdoe@example.com")
	_ = prior.Set("email", "jdoe@example.com")
	_ = prior.Set("is_sso", true)
	_ = prior.Set("is_admin", false)
	_ = prior.Set("scopes", []string{"user.profile.read"})
	_ = prior.Set("subuser_access", []map[string]interface{}{
		{"id": 111, "permission_type": "admin"},
	})
	state := prior.State()

	subuserAccess := []interface{}{
		map[string]interface{}{"id": 111, "permission_type": "admin"},
	}

	tests := []struct {
		name            string
		create          bool
		scopes          interface{}
		wantErr         bool
		wantErrContains string
	}{
		// The API cannot revoke root scopes for this teammate, so an explicit
		// empty list must fail the plan instead of applying as a no-op.
		{name: "explicit empty scopes", scopes: []interface{}{}, wantErr: true, wantErrContains: "scopes cannot be managed while subuser_access is set"},
		{name: "different scopes", scopes: []interface{}{"mail.send"}, wantErr: true, wantErrContains: "scopes cannot be managed while subuser_access is set"},
		{name: "unchanged scopes", scopes: []interface{}{"user.profile.read"}, wantErr: false},
		// An explicit "scopes = []" on create is rejected by configDeclaresScopes,
		// which needs the raw configuration Terraform sends on a real plan; this
		// harness cannot supply it, so the case only pins that nothing else fires.
		{name: "empty scopes on create", create: true, scopes: []interface{}{}, wantErr: false},
		{name: "scopes on create", create: true, scopes: []interface{}{"mail.send"}, wantErr: true, wantErrContains: "scopes cannot be managed while subuser_access is set"},
		// A create that leaves scopes unset is the path the placeholder exists
		// for; the unknown value must defer, not fail.
		{name: "unset scopes on create", create: true, wantErr: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := map[string]interface{}{
				"email":          "jdoe@example.com",
				"is_sso":         true,
				"is_admin":       false,
				"subuser_access": subuserAccess,
			}
			if tt.scopes != nil {
				raw["scopes"] = tt.scopes
			}

			priorState := state
			if tt.create {
				priorState = nil
			}

			_, err := r.Diff(context.Background(), priorState, terraform.NewResourceConfigRaw(raw), nil)
			if tt.wantErr {
				if err == nil {
					t.Fatal("Diff() succeeded, want an error explaining that scopes cannot change alongside subuser_access")
				}
				if !strings.Contains(err.Error(), tt.wantErrContains) {
					t.Errorf("Diff() error = %v, want the subuser_access scope explanation", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Diff() unexpected error: %v", err)
			}
		})
	}
}

func TestTeammateUnknownSubuserAccessDefersChecks(t *testing.T) {
	r := resourceSendgridTeammate()

	// The SDK's unknown-value sentinel; its own hcl2shim package is internal.
	const unknown = "74D93920-ED26-11E3-AC10-0800200C9A66"

	// subuser_access as a whole is unknown at plan time (for example
	// "subuser_access = var.blocks" where the variable is not resolved yet).
	// Neither check can decide anything on that, so the plan must not fail.
	config := terraform.NewResourceConfigRaw(map[string]interface{}{
		"email":          "jdoe@example.com",
		"is_sso":         true,
		"is_admin":       false,
		"scopes":         []interface{}{"mail.send"},
		"subuser_access": unknown,
	})

	if _, err := r.Diff(context.Background(), nil, config, nil); err != nil {
		t.Fatalf("Diff() with unknown subuser_access returned %v, want the checks deferred", err)
	}
}

func TestTeammatePermissionTypeValidation(t *testing.T) {
	r := resourceSendgridTeammate()
	elem := r.Schema["subuser_access"].Elem.(*schema.Resource)
	vf := elem.Schema["permission_type"].ValidateFunc
	if vf == nil {
		t.Fatal("permission_type should have a ValidateFunc")
	}
	// Per the SendGrid API, permission_type is either "admin" or "restricted".
	for _, valid := range []string{"admin", "restricted"} {
		if _, errs := vf(valid, "permission_type"); len(errs) != 0 {
			t.Errorf("%q should be valid, got %v", valid, errs)
		}
	}
	// "full" is not a real API value and must be rejected; so must typos.
	for _, invalid := range []string{"full", "typo"} {
		if _, errs := vf(invalid, "permission_type"); len(errs) == 0 {
			t.Errorf("%q should be rejected at plan time", invalid)
		}
	}
}

func TestTeammateResourceSchema(t *testing.T) {
	r := resourceSendgridTeammate()

	tests := []struct {
		field    string
		required bool
		computed bool
	}{
		{"email", true, false},
		{"is_admin", true, false},
		{"is_sso", true, false},
		{"first_name", false, false},
		{"last_name", false, false},
		{"scopes", false, true},
		{"username", false, false},
		{"user_status", false, true},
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
			if s.Computed != tt.computed {
				t.Errorf("%s Computed = %v, want %v", tt.field, s.Computed, tt.computed)
			}
		})
	}

	if r.Importer == nil {
		t.Error("resource should have an Importer configured")
	}
}

// TestTeammateCreate_SubuserOnly locks in the create-time fix: a placeholder
// scope for the create call, never resent by the subuser_access follow-up.
func TestTeammateCreate_SubuserOnly(t *testing.T) {
	var createBody, patchBody map[string]interface{}

	mux := http.NewServeMux()
	mux.HandleFunc("/sso/teammates", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &createBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"username":"jdoe@example.com","email":"jdoe@example.com","first_name":"John","last_name":"Doe","is_sso":true}`))
	})
	mux.HandleFunc("/sso/teammates/jdoe@example.com", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch {
			http.NotFound(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &patchBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"username":"jdoe@example.com","email":"jdoe@example.com"}`))
	})
	mux.HandleFunc("/teammates", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"result":[{"username":"jdoe@example.com","email":"jdoe@example.com"}]}`))
	})
	mux.HandleFunc("/teammates/jdoe@example.com", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"username":"jdoe@example.com","email":"jdoe@example.com","first_name":"John","last_name":"Doe","is_admin":false,"is_sso":true,"user_type":"teammate"}`))
	})
	mux.HandleFunc("/teammates/jdoe@example.com/subuser_access", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"has_restricted_subuser_access":true,"subuser_access":[{"id":111,"permission_type":"admin"}]}`))
	})

	server, config := setupTeammateMockServer(mux)
	defer server.Close()

	r := resourceSendgridTeammate()
	d := r.TestResourceData()
	_ = d.Set("email", "jdoe@example.com")
	_ = d.Set("first_name", "John")
	_ = d.Set("last_name", "Doe")
	_ = d.Set("is_admin", false)
	_ = d.Set("is_sso", true)
	_ = d.Set("subuser_access", []interface{}{
		map[string]interface{}{"id": 111, "permission_type": "admin"},
	})

	// Any diagnostic here is a regression: the read-back check must not report the
	// placeholder this create injected, and a warning would not trip HasError().
	if diags := resourceSendgridTeammateCreate(context.Background(), d, config); len(diags) != 0 {
		t.Fatalf("Create() returned unexpected error: %v", diags)
	}

	createScopes, _ := createBody["scopes"].([]interface{})
	if len(createScopes) != 1 || createScopes[0] != "user.profile.read" {
		t.Errorf("create body scopes = %v, want exactly [user.profile.read] so SendGrid accepts the create", createBody["scopes"])
	}

	if _, ok := patchBody["scopes"]; ok {
		t.Errorf("subuser_access patch body = %v, must not include scopes", patchBody)
	}
	if _, ok := patchBody["subuser_access"]; !ok {
		t.Errorf("subuser_access patch body = %v, want subuser_access", patchBody)
	}
}

// TestTeammateUpdate_SubuserAccess locks in that scopes is never resent once
// subuser_access is managed, even if a stray value is still configured.
func TestTeammateUpdate_SubuserAccess(t *testing.T) {
	var patchBody map[string]interface{}

	mux := http.NewServeMux()
	mux.HandleFunc("/teammates", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"result":[{"username":"jdoe@example.com","email":"jdoe@example.com"}]}`))
	})
	mux.HandleFunc("/sso/teammates/jdoe@example.com", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch {
			http.NotFound(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &patchBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"username":"jdoe@example.com","email":"jdoe@example.com"}`))
	})
	mux.HandleFunc("/teammates/jdoe@example.com", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"username":"jdoe@example.com","email":"jdoe@example.com","first_name":"John","last_name":"Doe","is_admin":false,"is_sso":true,"user_type":"active"}`))
	})
	mux.HandleFunc("/teammates/jdoe@example.com/subuser_access", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"has_restricted_subuser_access":true,"subuser_access":[{"id":111,"permission_type":"admin"}]}`))
	})

	server, config := setupTeammateMockServer(mux)
	defer server.Close()

	r := resourceSendgridTeammate()
	d := r.TestResourceData()
	d.SetId("jdoe@example.com")
	_ = d.Set("email", "jdoe@example.com")
	_ = d.Set("first_name", "John")
	_ = d.Set("last_name", "Doe")
	_ = d.Set("is_admin", false)
	_ = d.Set("is_sso", true)
	_ = d.Set("user_status", "active")
	// Stray leftover scope - must not be resent alongside subuser_access.
	_ = d.Set("scopes", []interface{}{"user.profile.read"})
	_ = d.Set("subuser_access", []interface{}{
		map[string]interface{}{"id": 111, "permission_type": "admin"},
	})

	// Same here: scopes are deliberately not sent, so the read-back check must stay
	// silent about them. A warning would slip past HasError().
	if diags := resourceSendgridTeammateUpdate(context.Background(), d, config); len(diags) != 0 {
		t.Fatalf("Update() returned unexpected error: %v", diags)
	}

	if _, ok := patchBody["scopes"]; ok {
		t.Errorf("update patch body = %v, must not include scopes alongside subuser_access", patchBody)
	}
	if _, ok := patchBody["subuser_access"]; !ok {
		t.Errorf("update patch body = %v, want subuser_access", patchBody)
	}
}

func TestUnpersistedScopes(t *testing.T) {
	tests := []struct {
		name       string
		isAdmin    bool
		userStatus string
		persisted  []string
		requested  []string
		want       []string
	}{
		{
			name:       "scope dropped by sendgrid",
			userStatus: "active",
			persisted:  []string{"mail.send"},
			requested:  []string{"mail.send", "user.profile.update"},
			want:       []string{"user.profile.update"},
		},
		{
			name:       "every scope persisted",
			userStatus: "active",
			persisted:  []string{"mail.send", "templates.read"},
			requested:  []string{"templates.read", "mail.send"},
			want:       nil,
		},
		{
			name:       "pending teammate reports no scopes yet",
			userStatus: "pending",
			requested:  []string{"mail.send"},
			want:       nil,
		},
		{
			name:       "admin teammate tracks no scopes",
			isAdmin:    true,
			userStatus: "active",
			requested:  []string{"mail.send"},
			want:       nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := resourceSendgridTeammate().TestResourceData()
			d.SetId("jdoe@example.com")
			if err := d.Set("is_admin", tt.isAdmin); err != nil {
				t.Fatalf("set is_admin: %v", err)
			}
			if err := d.Set("user_status", tt.userStatus); err != nil {
				t.Fatalf("set user_status: %v", err)
			}
			if err := d.Set("scopes", tt.persisted); err != nil {
				t.Fatalf("set scopes: %v", err)
			}

			if got := unpersistedScopes(d, tt.requested); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("unpersistedScopes() = %v, want %v", got, tt.want)
			}

			diags := warnUnpersistedScopes(d, tt.requested)
			if len(tt.want) == 0 {
				if len(diags) != 0 {
					t.Fatalf("warnUnpersistedScopes() = %v, want no diagnostics", diags)
				}
				return
			}
			if len(diags) != 1 || diags[0].Severity != diag.Warning {
				t.Fatalf("warnUnpersistedScopes() = %v, want one warning", diags)
			}
			if !strings.Contains(diags[0].Detail, tt.want[0]) {
				t.Errorf("warning detail %q does not name %q", diags[0].Detail, tt.want[0])
			}
		})
	}
}

func TestSubuserAccessScopePolicy(t *testing.T) {
	block := func(scopes []string) []interface{} {
		return []interface{}{map[string]interface{}{
			"id":              1,
			"permission_type": "restricted",
			"scopes":          scopes,
		}}
	}

	tests := []struct {
		name        string
		scopes      []string
		wantErr     bool
		wantWritten []string
	}{
		{
			name:        "automatic scope in a block is rejected and never written",
			scopes:      []string{"mail.send", "user.profile.update"},
			wantErr:     true,
			wantWritten: []string{"mail.send"},
		},
		{
			name:        "ordinary scopes pass and are written unchanged",
			scopes:      []string{"mail.send", "templates.read"},
			wantErr:     false,
			wantWritten: []string{"mail.send", "templates.read"},
		},
		{
			name:        "block without scopes is not validated",
			scopes:      nil,
			wantErr:     false,
			wantWritten: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := resourceSendgridTeammate().TestResourceData()
			if err := d.Set("subuser_access", block(tt.scopes)); err != nil {
				t.Fatalf("set subuser_access: %v", err)
			}

			diags := validateSubuserAccessScopes(d)
			if got := diags.HasError(); got != tt.wantErr {
				t.Fatalf("validateSubuserAccessScopes() error = %v (%v), want %v", got, diags, tt.wantErr)
			}

			// The write payload must drop exactly what flattenSubuserAccess drops on
			// read, or the block re-plans forever.
			entries := extractSubuserAccess(d)
			if len(entries) != 1 {
				t.Fatalf("extractSubuserAccess() returned %d entries, want 1", len(entries))
			}
			written := append([]string(nil), entries[0].Scopes...)
			sort.Strings(written)
			want := append([]string(nil), tt.wantWritten...)
			sort.Strings(want)
			if !reflect.DeepEqual(written, want) {
				t.Errorf("written scopes = %v, want %v", written, want)
			}
		})
	}
}

// scopes became Optional+Computed for every teammate, not only those with
// subuser_access. This pins what that changed for everyone else: omitting scopes
// now keeps the teammate's current scopes instead of planning them away.
func TestTeammateOmittedScopesKeepServerValueWithoutSubuserAccess(t *testing.T) {
	r := resourceSendgridTeammate()

	prior := r.Data(nil)
	prior.SetId("jdoe@example.com")
	_ = prior.Set("email", "jdoe@example.com")
	_ = prior.Set("is_sso", true)
	_ = prior.Set("is_admin", false)
	_ = prior.Set("scopes", []string{"mail.send", "templates.read"})
	state := prior.State()

	config := terraform.NewResourceConfigRaw(map[string]interface{}{
		"email":    "jdoe@example.com",
		"is_sso":   true,
		"is_admin": false,
	})

	diff, err := r.Diff(context.Background(), state, config, nil)
	if err != nil {
		t.Fatalf("Diff() unexpected error: %v", err)
	}
	if diff != nil {
		if attr, ok := diff.Attributes["scopes.#"]; ok {
			t.Errorf("omitting scopes planned a change to them (%#v); Computed must keep the server value", attr)
		}
	}
}

// The subuser_access endpoint returns every subuser for an administrator, with
// has_restricted_subuser_access false. Recording those entries would make the
// next update send has_restricted_subuser_access = true next to is_admin, a
// combination the API rejects, so Read must key on the flag and not the list.
func TestTeammateRead_UnrestrictedSubuserAccessIsNotRecorded(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/teammates", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"result":[{"username":"jdoe@example.com","email":"jdoe@example.com"}]}`))
	})
	mux.HandleFunc("/teammates/jdoe@example.com", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"username":"jdoe@example.com","email":"jdoe@example.com","is_admin":true,"is_sso":true,"user_type":"active"}`))
	})
	mux.HandleFunc("/teammates/jdoe@example.com/subuser_access", func(w http.ResponseWriter, r *http.Request) {
		// Every subuser, as returned for an administrator.
		_, _ = w.Write([]byte(`{"has_restricted_subuser_access":false,"subuser_access":[{"id":111,"permission_type":"admin"},{"id":222,"permission_type":"admin"}]}`))
	})

	server, config := setupTeammateMockServer(mux)
	defer server.Close()

	r := resourceSendgridTeammate()
	d := r.TestResourceData()
	d.SetId("jdoe@example.com")

	if diags := resourceSendgridTeammateRead(context.Background(), d, config); diags.HasError() {
		t.Fatalf("Read() returned unexpected error: %v", diags)
	}

	if got := d.Get("subuser_access").(*schema.Set).Len(); got != 0 {
		t.Errorf("subuser_access recorded %d entries for an unrestricted teammate, want 0", got)
	}
}

// fakePendingInvites serves the teammate endpoints for an account whose only
// teammate is a pending invitation.
type fakePendingInvites struct {
	token   string
	email   string // the address of the pending invitation, invitee@example.com when empty
	scopes  []string
	isAdmin bool
	changes []string
	active  []string // addresses of teammates who have accepted
	fail    int      // invitations to refuse with a server error before sending one
}

func (f *fakePendingInvites) mux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /teammates", func(w http.ResponseWriter, _ *http.Request) {
		users := make([]string, 0, len(f.active))
		for i, email := range f.active {
			users = append(users, fmt.Sprintf(`{"username":"user%d","email":%q,"user_type":"teammate"}`, i, email))
		}

		_, _ = w.Write([]byte(`{"result":[` + strings.Join(users, ",") + `]}`))
	})
	mux.HandleFunc("DELETE /teammates/{username}", func(w http.ResponseWriter, r *http.Request) {
		f.changes = append(f.changes, "DELETE ACTIVE "+r.PathValue("username"))
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /teammates/pending", func(w http.ResponseWriter, _ *http.Request) {
		if f.token == "" {
			_, _ = w.Write([]byte(`{"result":[]}`))

			return
		}

		scopes, _ := json.Marshal(f.scopes)
		email := f.email
		if email == "" {
			email = "invitee@example.com"
		}

		_, _ = fmt.Fprintf(w, `{"result":[{"token":%q,"email":%q,"is_admin":%t,"scopes":%s}]}`,
			f.token, email, f.isAdmin, scopes)
	})
	mux.HandleFunc("DELETE /teammates/pending/{token}", func(w http.ResponseWriter, r *http.Request) {
		f.changes = append(f.changes, "DELETE "+r.PathValue("token"))
		f.token = ""
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /teammates", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Email   string   `json:"email"`
			Scopes  []string `json:"scopes"`
			IsAdmin bool     `json:"is_admin"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		logged := slices.Clone(body.Scopes)
		slices.Sort(logged)
		f.changes = append(f.changes, "POST "+strings.Join(logged, ","))
		if f.fail > 0 {
			f.fail--
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"errors":[{"message":"unavailable"}]}`))

			return
		}

		f.token, f.email, f.scopes, f.isAdmin = "token-2", body.Email, body.Scopes, body.IsAdmin
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(w, `{"email":%q,"scopes":%s,"is_admin":%t}`, body.Email, mustJSON(body.Scopes), body.IsAdmin)
	})

	return mux
}

func mustJSON(v interface{}) string {
	b, _ := json.Marshal(v)

	return string(b)
}

// SendGrid cannot change a pending invitation. Changing the scopes of a pending
// teammate replaces the invitation with one that carries them, instead of
// skipping the change and showing it in every plan.
func TestTeammateUpdate_PendingInvitationIsReplaced(t *testing.T) {
	api := &fakePendingInvites{token: "token-1", scopes: []string{"mail.send"}}
	server, config := setupTeammateMockServer(api.mux())
	defer server.Close()

	r := resourceSendgridTeammate()
	d := r.Data(&terraform.InstanceState{
		ID: "invitee@example.com",
		Attributes: map[string]string{
			"id": "invitee@example.com", "email": "invitee@example.com", "is_admin": "false", "is_sso": "false",
			"user_status": "pending", "scopes.#": "1", "scopes.0": "mail.send",
		},
	})
	_ = d.Set("scopes", []interface{}{"mail.send", "stats.read"})

	if diags := resourceSendgridTeammateUpdate(context.Background(), d, config); diags.HasError() {
		t.Fatalf("Update() returned unexpected error: %v", diags)
	}

	if len(api.changes) != 2 || api.changes[0] != "DELETE token-1" ||
		!sameScopes(strings.TrimPrefix(api.changes[1], "POST "), "mail.send,stats.read") {
		t.Errorf("Update() sent %v, want the pending invitation removed and one with both scopes sent", api.changes)
	}

	if got := d.Get("scopes").(*schema.Set).Len(); got != 2 {
		t.Errorf("Update() left %d scopes in state, want 2", got)
	}
}

func sameScopes(a, b string) bool {
	x, y := strings.Split(a, ","), strings.Split(b, ",")
	slices.Sort(x)
	slices.Sort(y)

	return slices.Equal(x, y)
}

func pendingTeammate(email string) *schema.ResourceData {
	return resourceSendgridTeammate().Data(&terraform.InstanceState{
		ID: email,
		Attributes: map[string]string{
			"id": email, "email": email, "is_admin": "false", "is_sso": "false",
			"user_status": "pending", "scopes.#": "1", "scopes.0": "mail.send",
		},
	})
}

// The invitation was accepted after the plan was made: the teammate is active
// now and must not be removed to send a new invitation.
func TestTeammateUpdate_InvitationAcceptedMeanwhile(t *testing.T) {
	api := &fakePendingInvites{active: []string{"invitee@example.com"}}
	server, config := setupTeammateMockServer(api.mux())
	defer server.Close()

	d := pendingTeammate("invitee@example.com")
	_ = d.Set("scopes", []interface{}{"mail.send", "stats.read"})

	diags := resourceSendgridTeammateUpdate(context.Background(), d, config)

	if !diags.HasError() || !strings.Contains(diags[0].Summary, "no longer pending") {
		t.Fatalf("Update() = %v, want an error saying the invitation is no longer pending", diags)
	}
	if len(api.changes) != 0 {
		t.Errorf("Update() sent %v, want nothing", api.changes)
	}
}

// Another address is another teammate: SendGrid cannot change a teammate's
// address, and an update by the new address would reach whoever has it.
func TestTeammateEmailChangeReplaces(t *testing.T) {
	r := resourceSendgridTeammate()
	state := &terraform.InstanceState{ID: "old@example.com", Attributes: map[string]string{
		"id": "old@example.com", "email": "old@example.com", "is_admin": "false", "is_sso": "false",
		"user_status": "pending", "scopes.#": "1", "scopes.0": "mail.send",
	}}

	diff, err := r.Diff(context.Background(), state, terraform.NewResourceConfigRaw(map[string]interface{}{
		"email": "colleague@example.com", "is_admin": false, "is_sso": false, "scopes": []interface{}{"mail.send"},
	}), nil)
	if err != nil {
		t.Fatalf("Diff() error: %v", err)
	}

	if diff == nil || !diff.RequiresNew() {
		t.Errorf("changing email should replace the teammate, diff %v", diff)
	}
}

// A pending invitation cannot turn into an SSO teammate in place: the SSO
// update would look the teammate up as an active one.
func TestTeammateUpdate_PendingSSOChangeRejected(t *testing.T) {
	api := &fakePendingInvites{token: "token-1", scopes: []string{"mail.send"}}
	server, config := setupTeammateMockServer(api.mux())
	defer server.Close()

	// HasChange reads the plan, so the data comes from a real diff.
	r := resourceSendgridTeammate()
	state := pendingTeammate("invitee@example.com").State()
	diff, err := r.Diff(context.Background(), state, terraform.NewResourceConfigRaw(map[string]interface{}{
		"email": "invitee@example.com", "is_admin": false, "is_sso": true, "scopes": []interface{}{"mail.send"},
	}), nil)
	if err != nil {
		t.Fatalf("Diff() error: %v", err)
	}

	d, err := schema.InternalMap(r.SchemaMap()).Data(state, diff)
	if err != nil {
		t.Fatalf("Data() error: %v", err)
	}

	diags := resourceSendgridTeammateUpdate(context.Background(), d, config)
	if !diags.HasError() || !strings.Contains(diags[0].Summary, "is_sso cannot change") {
		t.Fatalf("Update() = %v, want is_sso rejected", diags)
	}
	if len(api.changes) != 0 {
		t.Errorf("Update() sent %v, want nothing", api.changes)
	}
}

// The old invitation was removed and the new one could not be sent: the
// previous invitation is sent again with its permissions, so a configuration
// that leaves scopes unset does not lose them.
func TestTeammateUpdate_PendingReplacementFails(t *testing.T) {
	tests := []struct {
		name     string
		fail     int
		changes  []string
		scopes   []string // of the invitation SendGrid has in the end
		restored bool
	}{
		{"previous invitation restored", 1,
			[]string{"DELETE token-1", "POST mail.send,stats.read", "POST mail.send"}, []string{"mail.send"}, true},
		{"restore fails too", 2,
			[]string{"DELETE token-1", "POST mail.send,stats.read", "POST mail.send"}, nil, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := &fakePendingInvites{token: "token-1", scopes: []string{"mail.send"}, fail: tt.fail}
			server, config := setupTeammateMockServer(api.mux())
			defer server.Close()

			d := pendingTeammate("invitee@example.com")
			_ = d.Set("scopes", []interface{}{"mail.send", "stats.read"})

			diags := resourceSendgridTeammateUpdate(context.Background(), d, config)
			if !diags.HasError() {
				t.Fatal("Update() succeeded, want an error")
			}

			if strings.Join(api.changes, " | ") != strings.Join(tt.changes, " | ") {
				t.Errorf("requests = %v, want %v", api.changes, tt.changes)
			}

			if tt.restored {
				if api.token == "" || strings.Join(api.scopes, ",") != strings.Join(tt.scopes, ",") {
					t.Errorf("invitation = %q %v, want the previous one with %v", api.token, api.scopes, tt.scopes)
				}
				if !strings.Contains(diags[0].Summary, "previous invitation was sent again") {
					t.Errorf("error = %q, want it to say the previous invitation was restored", diags[0].Summary)
				}
			} else if !strings.Contains(diags[0].Summary, "could not be sent again either") {
				t.Errorf("error = %q, want it to say nothing was restored", diags[0].Summary)
			}
			if d.Id() != "invitee@example.com" {
				t.Errorf("ID = %q, want it kept", d.Id())
			}
		})
	}
}
