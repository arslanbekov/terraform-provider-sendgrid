package sendgrid

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	sendgrid "github.com/arslanbekov/terraform-provider-sendgrid/sdk"
	"github.com/hashicorp/terraform-plugin-log/tflogtest"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

func setupLinkBrandingMockServer(handler http.Handler) (*httptest.Server, *Config) {
	server := httptest.NewServer(handler)
	config := &Config{
		APIKey: "test-api-key",
		Host:   server.URL,
	}
	return server, config
}

func TestLinkBrandingRead_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/whitelabel/links/456", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{
			"id": 456,
			"domain": "example.com",
			"subdomain": "mail",
			"username": "testuser",
			"default": true,
			"valid": true,
			"dns": {
				"domain_cname": {
					"valid": true,
					"type": "cname",
					"host": "mail.example.com",
					"data": "sendgrid.net"
				},
				"owner_cname": {
					"valid": true,
					"type": "cname",
					"host": "owner.example.com",
					"data": "sendgrid.net"
				}
			}
		}`))
	})

	server, config := setupLinkBrandingMockServer(mux)
	defer server.Close()

	r := resourceSendgridLinkBranding()
	d := r.TestResourceData()
	d.SetId("456")

	diags := resourceSendgridLinkBrandingRead(context.Background(), d, config)

	if diags.HasError() {
		t.Fatalf("Read() returned unexpected error: %v", diags)
	}
	if d.Get("domain") != "example.com" {
		t.Errorf("Read() domain = %v, want %q", d.Get("domain"), "example.com")
	}
	if d.Get("subdomain") != "mail" {
		t.Errorf("Read() subdomain = %v, want %q", d.Get("subdomain"), "mail")
	}
	if d.Get("username") != "testuser" {
		t.Errorf("Read() username = %v, want %q", d.Get("username"), "testuser")
	}
	if d.Get("is_default") != true {
		t.Errorf("Read() is_default = %v, want true", d.Get("is_default"))
	}
	if d.Get("valid") != true {
		t.Errorf("Read() valid = %v, want true", d.Get("valid"))
	}

	dns := d.Get("dns").([]interface{})
	if len(dns) != 2 {
		t.Fatalf("Read() dns length = %d, want 2", len(dns))
	}

	first := dns[0].(map[string]interface{})
	if first["type"] != "cname" {
		t.Errorf("Read() dns[0].type = %v, want %q", first["type"], "cname")
	}
	if first["host"] != "mail.example.com" {
		t.Errorf("Read() dns[0].host = %v, want %q", first["host"], "mail.example.com")
	}
}

// autoSSLLinkBrandingJSON follows SendGrid's own example of a link created with auto_ssl.
const autoSSLLinkBrandingJSON = `{
	"id": 456,
	"domain": "example.com",
	"subdomain": "url3629",
	"username": "parent",
	"default": false,
	"valid": false,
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
	"region": "eu",
	"auto_ssl": true,
	"auto_ssl_available": true
}`

// readLinkBranding456 runs Read for link 456 against a server that answers with body.
func readLinkBranding456(t *testing.T, d *schema.ResourceData, body string) {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("/whitelabel/links/456", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
	})

	server, config := setupLinkBrandingMockServer(mux)
	defer server.Close()

	d.SetId("456")

	if diags := resourceSendgridLinkBrandingRead(context.Background(), d, config); diags.HasError() {
		t.Fatalf("Read() returned unexpected error: %v", diags)
	}
}

func TestLinkBrandingRead_AutoSSL(t *testing.T) {
	d := resourceSendgridLinkBranding().TestResourceData()

	readLinkBranding456(t, d, autoSSLLinkBrandingJSON)

	if d.Get("region") != "eu" {
		t.Errorf("Read() region = %v, want %q", d.Get("region"), "eu")
	}
	if d.Get("auto_ssl") != true {
		t.Errorf("Read() auto_ssl = %v, want true", d.Get("auto_ssl"))
	}
	if d.Get("auto_ssl_available") != true {
		t.Errorf("Read() auto_ssl_available = %v, want true", d.Get("auto_ssl_available"))
	}

	// The certificate records follow the two link branding records, so a
	// configuration that publishes every entry of `dns` covers them too.
	want := []struct{ recordType, host, data string }{
		{"cname", "url3629.example.com", "click.sendgrid.net"},
		{"cname", "8119916.example.com", "sendgrid.net"},
		{"cname", "_acme-challenge.url3629.example.com", "url3629.example.com.4a767ed83ff78982.dcv.cloudflare.com"},
		{"txt", "_cf-custom-hostname.url3629.example.com", "06231e2e-5d7c-40c0-9b4a-ee31c2a8e98b"},
	}

	dns := d.Get("dns").([]interface{})
	if len(dns) != len(want) {
		t.Fatalf("Read() dns length = %d, want %d", len(dns), len(want))
	}

	for i, w := range want {
		got := dns[i].(map[string]interface{})
		if got["type"] != w.recordType || got["host"] != w.host || got["data"] != w.data {
			t.Errorf("Read() dns[%d] = %v, want %+v", i, got, w)
		}
	}
}

// A response that says nothing about region or auto_ssl must leave state as it
// is: both force a replacement, so a guessed value would destroy a working link.
func TestLinkBrandingRead_KeepsUnreportedRegionAndAutoSSL(t *testing.T) {
	d := resourceSendgridLinkBranding().TestResourceData()
	_ = d.Set("region", "eu")
	_ = d.Set("auto_ssl", true)

	readLinkBranding456(t, d, `{"id":456,"domain":"example.com","subdomain":"click","dns":{}}`)

	if d.Get("region") != "eu" {
		t.Errorf("Read() region = %v, want the state value %q", d.Get("region"), "eu")
	}
	if d.Get("auto_ssl") != true {
		t.Errorf("Read() auto_ssl = %v, want the state value true", d.Get("auto_ssl"))
	}
	if d.Get("auto_ssl_available") != false {
		t.Errorf("Read() auto_ssl_available = %v, want false", d.Get("auto_ssl_available"))
	}
}

func TestLinkBrandingRead_ReportedAutoSSLFalseWins(t *testing.T) {
	d := resourceSendgridLinkBranding().TestResourceData()
	_ = d.Set("auto_ssl", true)

	readLinkBranding456(t, d, `{"id":456,"domain":"example.com","auto_ssl":false,"dns":{}}`)

	if d.Get("auto_ssl") != false {
		t.Errorf("Read() auto_ssl = %v, want the reported false", d.Get("auto_ssl"))
	}
}

// An imported link has no auto_ssl in state; the certificate records give it away.
func TestLinkBrandingRead_InfersAutoSSLFromCertificateRecords(t *testing.T) {
	d := resourceSendgridLinkBranding().TestResourceData()

	readLinkBranding456(t, d, `{"id":456,"domain":"example.com","dns":{
		"acme_challenge_cname":{"type":"cname","host":"_acme-challenge.click.example.com","data":"x.dcv.cloudflare.com"}
	}}`)

	if d.Get("auto_ssl") != true {
		t.Errorf("Read() auto_ssl = %v, want true", d.Get("auto_ssl"))
	}
}

// Certificate records that come back empty are not records: a link without
// auto_ssl must not be taken for one that has it.
func TestLinkBrandingRead_EmptyCertificateRecordsAreNotAutoSSL(t *testing.T) {
	d := resourceSendgridLinkBranding().TestResourceData()

	readLinkBranding456(t, d, `{"id":456,"domain":"example.com","dns":{
		"domain_cname":{"type":"cname","host":"click.example.com","data":"sendgrid.net"},
		"acme_challenge_cname":{},
		"cf_custom_hostname_txt":{}
	}}`)

	if _, set := d.GetOk("auto_ssl"); set {
		t.Errorf("Read() auto_ssl = %v, want it left unset", d.Get("auto_ssl"))
	}
	if got := len(d.Get("dns").([]interface{})); got != 1 {
		t.Errorf("Read() dns has %d records, want 1", got)
	}
}

// plainGetOfAutoSSLLinkJSON is the same link as autoSSLLinkBrandingJSON, read
// back the way the API reference documents a link branding: without region,
// auto_ssl or the certificate records.
const plainGetOfAutoSSLLinkJSON = `{
	"id": 456, "domain": "example.com", "subdomain": "url3629", "username": "parent", "default": false, "valid": false,
	"dns": {
		"domain_cname": {"valid": true, "type": "cname", "host": "url3629.example.com", "data": "click.sendgrid.net"},
		"owner_cname": {"valid": true, "type": "cname", "host": "8119916.example.com", "data": "sendgrid.net"}
	}
}`

// dnsHosts lists the hosts of the dns attribute in order: DNS resources read
// the records by index.
func dnsHosts(d *schema.ResourceData) []string {
	records, _ := d.Get("dns").([]interface{})
	hosts := make([]string, 0, len(records))

	for _, record := range records {
		hosts = append(hosts, record.(map[string]interface{})["host"].(string))
	}

	return hosts
}

var autoSSLLinkHosts = []string{
	"url3629.example.com", "8119916.example.com",
	"_acme-challenge.url3629.example.com", "_cf-custom-hostname.url3629.example.com",
}

// SendGrid is only known to return the certificate records in the create
// response. If the read that follows does not carry them, the link must still
// come out of Create with all four, or the records cannot be published.
func TestLinkBrandingCreate_DNSOnlyInPostResponse(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/whitelabel/links", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(autoSSLLinkBrandingJSON))
	})
	mux.HandleFunc("/whitelabel/links/456", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(plainGetOfAutoSSLLinkJSON))
	})

	server, config := setupLinkBrandingMockServer(mux)
	defer server.Close()

	d := schema.TestResourceDataRaw(t, resourceSendgridLinkBranding().Schema, map[string]interface{}{
		"domain": "example.com", "auto_ssl": true, "region": "eu",
	})

	if diags := resourceSendgridLinkBrandingCreate(context.Background(), d, config); diags.HasError() {
		t.Fatalf("Create() returned unexpected error: %v", diags)
	}

	if got := dnsHosts(d); !slices.Equal(got, autoSSLLinkHosts) {
		t.Errorf("Create() dns = %v, want %v", got, autoSSLLinkHosts)
	}
	if d.Get("auto_ssl") != true || d.Get("region") != "eu" {
		t.Errorf("Create() auto_ssl = %v, region = %v", d.Get("auto_ssl"), d.Get("region"))
	}
	// What the read does report is taken from it.
	if first := d.Get("dns").([]interface{})[0].(map[string]interface{}); first["valid"] != true {
		t.Errorf("Create() should refresh the records the read returns, got %v", first)
	}
}

// A refresh must not take the certificate records from state when the response
// leaves them out: they are needed for as long as the link lives.
func TestLinkBrandingRead_MissingCertificateRecords(t *testing.T) {
	d := resourceSendgridLinkBranding().TestResourceData()

	readLinkBranding456(t, d, autoSSLLinkBrandingJSON)
	readLinkBranding456(t, d, plainGetOfAutoSSLLinkJSON)

	if got := dnsHosts(d); !slices.Equal(got, autoSSLLinkHosts) {
		t.Errorf("Read() dns = %v, want %v", got, autoSSLLinkHosts)
	}
	if d.Get("auto_ssl") != true {
		t.Errorf("Read() auto_ssl = %v, want true", d.Get("auto_ssl"))
	}
}

// One certificate record in the response, the other only in state: both stay,
// in the order they have always had, and the reported one is refreshed.
func TestLinkBrandingRead_PartialCertificateRecords(t *testing.T) {
	tests := []struct {
		name   string
		record string
		index  int
	}{
		{
			"only the TXT record is returned",
			`"cf_custom_hostname_txt": {"valid": true, "type": "txt", "host": "_cf-custom-hostname.url3629.example.com", "data": "new"}`,
			3,
		},
		{
			"only the CNAME record is returned",
			`"acme_challenge_cname": {"valid": true, "type": "cname", "host": "_acme-challenge.url3629.example.com", "data": "new"}`,
			2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := resourceSendgridLinkBranding().TestResourceData()

			readLinkBranding456(t, d, autoSSLLinkBrandingJSON)
			readLinkBranding456(t, d, strings.Replace(plainGetOfAutoSSLLinkJSON,
				`"dns": {`, `"dns": {`+tt.record+`,`, 1))

			if got := dnsHosts(d); !slices.Equal(got, autoSSLLinkHosts) {
				t.Fatalf("Read() dns = %v, want %v", got, autoSSLLinkHosts)
			}

			for i, raw := range d.Get("dns").([]interface{}) {
				record := raw.(map[string]interface{})
				if refreshed := record["data"] == "new" && record["valid"] == true; refreshed != (i == tt.index) {
					t.Errorf("Read() dns[%d] = %v, want only record %d refreshed", i, record, tt.index)
				}
			}
		})
	}
}

// Records are kept only for a link that has auto_ssl. Anything else in state
// goes when SendGrid stops returning it.
// The CNAME kept from state is the one known to be the certificate's. A response
// that leaves out one of the two records every link has must not make that
// record pass for it: DNS resources would publish the wrong record at its index.
func TestLinkBrandingRead_CertificateCNAMEIsToldByName(t *testing.T) {
	const (
		ownerOnly = `{"id": 456, "domain": "example.com", "subdomain": "url3629", "username": "parent", "valid": false,
			"dns": {"owner_cname": {"valid": true, "type": "cname", "host": "8119916.example.com", "data": "sendgrid.net"}}}`
		domainOnly = `{"id": 456, "domain": "example.com", "subdomain": "url3629", "username": "parent", "valid": false,
			"dns": {"domain_cname": {"valid": true, "type": "cname", "host": "url3629.example.com", "data": "sendgrid.net"}}}`
		acme = "_acme-challenge.url3629.example.com"
		txt  = "_cf-custom-hostname.url3629.example.com"
	)

	// The same link, had SendGrid named the certificate's CNAME another way.
	renamed := strings.Replace(autoSSLLinkBrandingJSON, acme, "_dcv.url3629.example.com", 1)

	tests := []struct {
		name    string
		created string
		read    string
		want    []string
	}{
		{"domain record left out", autoSSLLinkBrandingJSON, ownerOnly, []string{"8119916.example.com", acme, txt}},
		{"owner record left out", autoSSLLinkBrandingJSON, domainOnly, []string{"url3629.example.com", acme, txt}},
		{
			// Under another name it is the CNAME that is neither of the two
			// every link has, as long as the response names both.
			"another name, both records returned",
			renamed, plainGetOfAutoSSLLinkJSON,
			[]string{"url3629.example.com", "8119916.example.com", "_dcv.url3629.example.com", txt},
		},
		{
			// With one of them left out that cannot be said, so no CNAME is kept
			// rather than the wrong one.
			"another name, domain record left out",
			renamed, ownerOnly,
			[]string{"8119916.example.com", txt},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := resourceSendgridLinkBranding().TestResourceData()

			readLinkBranding456(t, d, tt.created)
			readLinkBranding456(t, d, tt.read)

			if got := dnsHosts(d); !slices.Equal(got, tt.want) {
				t.Errorf("Read() dns = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLinkBrandingRead_DropsCertificateRecordsWithoutAutoSSL(t *testing.T) {
	d := resourceSendgridLinkBranding().TestResourceData()

	readLinkBranding456(t, d, autoSSLLinkBrandingJSON)
	readLinkBranding456(t, d, strings.Replace(plainGetOfAutoSSLLinkJSON, `"id": 456,`, `"id": 456, "auto_ssl": false,`, 1))

	if got := dnsHosts(d); !slices.Equal(got, autoSSLLinkHosts[:2]) {
		t.Errorf("Read() dns = %v, want %v", got, autoSSLLinkHosts[:2])
	}
}

// SendGrid documents auto_ssl_available without a type. A value the provider
// does not know reads as false, with a warning in the log: a change of the API
// must not go unnoticed.
func TestLinkBrandingRead_UnknownAutoSSLAvailableIsLogged(t *testing.T) {
	tests := []struct {
		value  string
		warned bool
	}{
		{`true`, false},
		{`false`, false},
		{`null`, false},
		{`"active"`, true},
		{`1`, true},
	}

	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			var logs bytes.Buffer

			ctx := tflogtest.RootLogger(context.Background(), &logs)
			d := resourceSendgridLinkBranding().TestResourceData()
			d.SetId("456")

			link := &sendgrid.LinkBranding{}

			body := `{"id":456,"domain":"example.com","auto_ssl_available":` + tt.value + `}`
			if err := json.Unmarshal([]byte(body), link); err != nil {
				t.Fatalf("cannot decode %s: %v", body, err)
			}

			if err := setLinkBranding(ctx, d, link); err != nil {
				t.Fatalf("setLinkBranding() returned unexpected error: %v", err)
			}

			if warned := strings.Contains(logs.String(), "auto_ssl_available"); warned != tt.warned {
				t.Errorf("warning logged = %t, want %t: %s", warned, tt.warned, logs.String())
			}
			if d.Get("auto_ssl_available") != (tt.value == `true`) {
				t.Errorf("auto_ssl_available = %v for %s", d.Get("auto_ssl_available"), tt.value)
			}
		})
	}
}

func createLinkBranding(t *testing.T, raw map[string]interface{}) (string, *schema.ResourceData) {
	t.Helper()

	var body string

	mux := http.NewServeMux()
	mux.HandleFunc("/whitelabel/links", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(autoSSLLinkBrandingJSON))
	})
	mux.HandleFunc("/whitelabel/links/456", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(autoSSLLinkBrandingJSON))
	})

	server, config := setupLinkBrandingMockServer(mux)
	defer server.Close()

	d := schema.TestResourceDataRaw(t, resourceSendgridLinkBranding().Schema, raw)

	if diags := resourceSendgridLinkBrandingCreate(context.Background(), d, config); diags.HasError() {
		t.Fatalf("Create() returned unexpected error: %v", diags)
	}

	return body, d
}

func TestLinkBrandingCreate_SendsRegionAndAutoSSL(t *testing.T) {
	body, d := createLinkBranding(t, map[string]interface{}{
		"domain":   "example.com",
		"region":   "eu",
		"auto_ssl": true,
	})

	want := `{"domain":"example.com","default":false,"dns":{"domain_cname":{},"owner_cname":{}},"region":"eu","auto_ssl":true}`
	if body != want {
		t.Errorf("Create() body = %s, want %s", body, want)
	}
	if d.Id() != "456" {
		t.Errorf("Create() ID = %q, want %q", d.Id(), "456")
	}
	if len(d.Get("dns").([]interface{})) != 4 {
		t.Errorf("Create() dns = %v, want the four records of an auto_ssl link", d.Get("dns"))
	}
}

func TestLinkBrandingCreate_OmitsUnsetRegionAndAutoSSL(t *testing.T) {
	body, _ := createLinkBranding(t, map[string]interface{}{
		"domain":     "example.com",
		"subdomain":  "click",
		"is_default": true,
	})

	want := `{"domain":"example.com","subdomain":"click","default":true,"dns":{"domain_cname":{},"owner_cname":{}}}`
	if body != want {
		t.Errorf("Create() body = %s, want %s", body, want)
	}
}

func TestLinkBrandingRead_NotFound(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/whitelabel/links/missing", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errors":[{"message":"not found"}]}`))
	})

	server, config := setupLinkBrandingMockServer(mux)
	defer server.Close()

	r := resourceSendgridLinkBranding()
	d := r.TestResourceData()
	d.SetId("missing")

	diags := resourceSendgridLinkBrandingRead(context.Background(), d, config)

	if diags.HasError() {
		t.Fatalf("Read() should not return error for 404, got: %v", diags)
	}
	if d.Id() != "" {
		t.Errorf("Read() should clear ID on 404, got: %s", d.Id())
	}
}

func TestLinkBrandingResourceSchema(t *testing.T) {
	r := resourceSendgridLinkBranding()

	tests := []struct {
		field    string
		required bool
		optional bool
		forceNew bool
	}{
		{"domain", true, false, true},
		{"subdomain", false, true, true},
		{"username", false, false, false},
		{"is_default", false, true, false},
		{"valid", false, true, false},
		{"region", false, true, true},
		{"auto_ssl", false, true, true},
		{"auto_ssl_available", false, false, false},
		{"dns", false, false, false},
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
