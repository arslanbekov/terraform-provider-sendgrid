package sendgrid_test

import (
	"context"
	"io"
	"net/http"
	"testing"

	sendgrid "github.com/arslanbekov/terraform-provider-sendgrid/sdk"
)

// autoSSLLinkJSON follows SendGrid's own example of a link created with auto_ssl.
const autoSSLLinkJSON = `{
	"id": 5629083,
	"user_id": 8119916,
	"domain": "example.com",
	"subdomain": "url3629",
	"username": "parent",
	"valid": false,
	"default": false,
	"legacy": false,
	"dns": {
		"domain_cname": {"valid": false, "type": "cname", "host": "url3629.example.com", "data": "click.sendgrid.net"},
		"owner_cname": {"valid": false, "type": "cname", "host": "8119916.example.com", "data": "sendgrid.net"},
		"acme_challenge_cname": {
			"valid": false,
			"type": "cname",
			"host": "_acme-challenge.url3629.example.com",
			"data": "url3629.example.com.4a767ed83ff78982.dcv.cloudflare.com"
		},
		"cf_custom_hostname_txt": {
			"valid": false,
			"type": "txt",
			"host": "_cf-custom-hostname.url3629.example.com",
			"data": "06231e2e-5d7c-40c0-9b4a-ee31c2a8e98b"
		}
	},
	"region": "global",
	"auto_ssl": true
}`

func TestClient_CreateLinkBranding_WithoutOptions(t *testing.T) {
	teardown := setup()
	defer teardown()

	var body string

	mux.HandleFunc("/whitelabel/links", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":456,"domain":"example.com","subdomain":"click","default":true}`))
	})
	client := sendgrid.NewClient("api-key", server.URL, "")

	link, reqErr := client.CreateLinkBranding(context.Background(), "example.com", "click", true)

	if reqErr.Err != nil {
		t.Fatalf("unexpected error: %v", reqErr.Err)
	}
	// The body a link without region or auto_ssl has always been created with:
	// neither option, nor the certificate records, may leak into it.
	want := `{"domain":"example.com","subdomain":"click","default":true,"dns":{"domain_cname":{},"owner_cname":{}}}`
	if body != want {
		t.Errorf("request body = %s, want %s", body, want)
	}
	if link.ID != 456 || link.AutoSSL != nil || link.Region != "" {
		t.Errorf("unexpected link: %+v", link)
	}
}

func TestClient_CreateLinkBranding_WithRegionAndAutoSSL(t *testing.T) {
	teardown := setup()
	defer teardown()

	var body string

	mux.HandleFunc("/whitelabel/links", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(autoSSLLinkJSON))
	})
	client := sendgrid.NewClient("api-key", server.URL, "")

	link, reqErr := client.CreateLinkBrandingWithOptions(context.Background(), sendgrid.CreateLinkBrandingOptions{
		Domain: "example.com", Region: "eu", AutoSSL: true,
	})

	if reqErr.Err != nil {
		t.Fatalf("unexpected error: %v", reqErr.Err)
	}
	want := `{"domain":"example.com","default":false,"dns":{"domain_cname":{},"owner_cname":{}},"region":"eu","auto_ssl":true}`
	if body != want {
		t.Errorf("request body = %s, want %s", body, want)
	}
	if link.AutoSSL == nil || !*link.AutoSSL || link.Region != "global" {
		t.Errorf("auto_ssl/region not parsed: auto_ssl=%v region=%q", link.AutoSSL, link.Region)
	}
	if link.DNS.ACMEChallengeCNAME == nil || link.DNS.ACMEChallengeCNAME.Host != "_acme-challenge.url3629.example.com" {
		t.Errorf("acme_challenge_cname not parsed: %+v", link.DNS.ACMEChallengeCNAME)
	}
	if link.DNS.CFCustomHostnameTXT == nil || link.DNS.CFCustomHostnameTXT.Type != "txt" ||
		link.DNS.CFCustomHostnameTXT.Data != "06231e2e-5d7c-40c0-9b4a-ee31c2a8e98b" {
		t.Errorf("cf_custom_hostname_txt not parsed: %+v", link.DNS.CFCustomHostnameTXT)
	}
	if link.IsAutoSSLAvailable() {
		t.Error("IsAutoSSLAvailable() = true for a link whose certificate is not reported yet")
	}
}

func TestClient_ReadLinkBranding_AutoSSLAvailable(t *testing.T) {
	tests := []struct {
		name  string
		field string
		want  bool
	}{
		{"true", `,"auto_ssl_available":true`, true},
		{"false", `,"auto_ssl_available":false`, false},
		{"absent", ``, false},
		// The field is documented without a type: anything else must still parse.
		{"not a boolean", `,"auto_ssl_available":"pending"`, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			teardown := setup()
			defer teardown()
			mux.HandleFunc("/whitelabel/links/456", func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"id":456,"domain":"example.com","auto_ssl":true` + tt.field + `}`))
			})
			client := sendgrid.NewClient("api-key", server.URL, "")

			link, reqErr := client.ReadLinkBranding(context.Background(), "456")

			if reqErr.Err != nil {
				t.Fatalf("unexpected error: %v", reqErr.Err)
			}
			if got := link.IsAutoSSLAvailable(); got != tt.want {
				t.Errorf("IsAutoSSLAvailable() = %v, want %v", got, tt.want)
			}
		})
	}
}
