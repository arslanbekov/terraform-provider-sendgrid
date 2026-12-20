package sendgrid_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	sendgrid "github.com/arslanbekov/terraform-provider-sendgrid/sdk"
)

func Test_parseDomainAuthentication(t *testing.T) { //nolint:funlen
	type args struct {
		respBody string
	}

	tests := []struct {
		name  string
		args  args
		want  *sendgrid.DomainAuthentication
		want1 sendgrid.RequestError
	}{
		{
			name: "not automatic security",
			args: args{respBody: `{"id":123,"user_id":234,"subdomain":"aaa","domain":"example.com","username":"user","ips":[],"custom_spf":false,"default":false,"legacy":false,"automatic_security":false,"valid":false,"dns":{"mail_server":{"valid":false,"type":"mx","host":"aaa.example.com","data":"mx.sendgrid.net."},"subdomain_spf":{"valid":false,"type":"txt","host":"bbb.example.com","data":"v=spf1 include:sendgrid.net ~all"},"dkim":{"valid":false,"type":"txt","host":"m1._domainkey.aaa.example.com","data":"k=rsa; t=s; p=ccc"}}}`}, //nolint:lll
			want: &sendgrid.DomainAuthentication{
				ID:                 123,
				UserID:             234,
				Domain:             "example.com",
				Subdomain:          "aaa",
				Username:           "user",
				IPs:                []string{},
				CustomSPF:          false,
				IsDefault:          false,
				AutomaticSecurity:  false,
				CustomDKIMSelector: "",
				Legacy:             false,
				Valid:              false,
				DNS: sendgrid.DomainAuthenticationDNS{
					MailServer: sendgrid.DomainAuthenticationDNSValue{
						Valid: false,
						Type:  "mx",
						Host:  "aaa.example.com",
						Data:  "mx.sendgrid.net.",
					},
					DKIM: sendgrid.DomainAuthenticationDNSValue{
						Valid: false,
						Type:  "txt",
						Host:  "m1._domainkey.aaa.example.com",
						Data:  "k=rsa; t=s; p=ccc",
					},
					SubDomainSPF: sendgrid.DomainAuthenticationDNSValue{
						Valid: false,
						Type:  "txt",
						Host:  "bbb.example.com",
						Data:  "v=spf1 include:sendgrid.net ~all",
					},
				},
			},
			want1: sendgrid.RequestError{StatusCode: 200, Err: nil},
		},
		{
			name: "automatic security",
			args: args{respBody: `{"id":123,"user_id":234,"subdomain":"aaa","domain":"example.com","username":"user","ips":[],"custom_spf":false,"default":false,"legacy":false,"automatic_security":true,"valid":false,"dns":{"mail_cname":{"valid":false,"type":"cname","host":"aaa.example.com","data":"u234.abc.sendgrid.net"},"dkim1":{"valid":false,"type":"cname","host":"s1._domainkey.example.com","data":"s1.domainkey.u234.abc.sendgrid.net"},"dkim2":{"valid":false,"type":"cname","host":"s2._domainkey.example.com","data":"s2.domainkey.u234.abc.sendgrid.net"}}}`}, //nolint:lll
			want: &sendgrid.DomainAuthentication{
				ID:                 123,
				UserID:             234,
				Domain:             "example.com",
				Subdomain:          "aaa",
				Username:           "user",
				IPs:                []string{},
				CustomSPF:          false,
				IsDefault:          false,
				AutomaticSecurity:  true,
				CustomDKIMSelector: "",
				Legacy:             false,
				Valid:              false,
				DNS: sendgrid.DomainAuthenticationDNS{
					MailCNAME: sendgrid.DomainAuthenticationDNSValue{
						Valid: false,
						Type:  "cname",
						Host:  "aaa.example.com",
						Data:  "u234.abc.sendgrid.net",
					},
					DKIM1: sendgrid.DomainAuthenticationDNSValue{
						Valid: false,
						Type:  "cname",
						Host:  "s1._domainkey.example.com",
						Data:  "s1.domainkey.u234.abc.sendgrid.net",
					},
					DKIM2: sendgrid.DomainAuthenticationDNSValue{
						Valid: false,
						Type:  "cname",
						Host:  "s2._domainkey.example.com",
						Data:  "s2.domainkey.u234.abc.sendgrid.net",
					},
				},
			},
			want1: sendgrid.RequestError{StatusCode: 200, Err: nil},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, got1 := sendgrid.ParseDomainAuthentication(tt.args.respBody)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parseDomainAuthentication() got = %v, want %v", got, tt.want)
			}
			if !errors.Is(got1.Err, tt.want1.Err) {
				t.Errorf("parseDomainAuthentication() got1 = %v, want %v", got1, tt.want1)
			}
		})
	}
}

var (
	mux    *http.ServeMux
	server *httptest.Server
)

func setup() func() {
	mux = http.NewServeMux()
	server = httptest.NewServer(mux)
	return func() {
		server.Close()
	}
}
func TestClient_ReadDomainAuthentication_Success(t *testing.T) {
	teardown := setup()
	defer teardown()
	mux.HandleFunc("/whitelabel/domains/123", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":123,"domain":"example.com","valid":true}`))
	})
	client := sendgrid.NewClient("api-key", server.URL, "")

	auth, reqErr := client.ReadDomainAuthentication(context.Background(), "123")

	if reqErr.Err != nil {
		t.Fatalf("ReadDomainAuthentication() unexpected error: %v", reqErr.Err)
	}
	if auth.ID != 123 {
		t.Errorf("ReadDomainAuthentication() ID = %d, want 123", auth.ID)
	}
	if !auth.Valid {
		t.Error("ReadDomainAuthentication() Valid = false, want true")
	}
}

func TestClient_ReadDomainAuthentication_NotFound(t *testing.T) {
	teardown := setup()
	defer teardown()
	mux.HandleFunc("/whitelabel/domains/999", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errors":[{"message":"not found"}]}`))
	})
	client := sendgrid.NewClient("api-key", server.URL, "")

	_, reqErr := client.ReadDomainAuthentication(context.Background(), "999")

	if reqErr.Err == nil {
		t.Fatal("ReadDomainAuthentication() expected error for 404, got nil")
	}
	if reqErr.StatusCode != http.StatusNotFound {
		t.Errorf("ReadDomainAuthentication() StatusCode = %d, want %d", reqErr.StatusCode, http.StatusNotFound)
	}
}

func TestClient_ReadDomainAuthentication_EmptyID(t *testing.T) {
	client := sendgrid.NewClient("api-key", "http://localhost", "")

	_, reqErr := client.ReadDomainAuthentication(context.Background(), "")

	if reqErr.Err == nil {
		t.Fatal("ReadDomainAuthentication() expected error for empty ID, got nil")
	}
}

func TestClient_ValidateDomainAuthentication_ShouldNotErrorForOkResponseCode(t *testing.T) {
	teardown := setup()
	defer teardown()
	mux.HandleFunc("/whitelabel/domains/123/validate", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"valid":true}`))
	})
	client := sendgrid.NewClient("api-key", server.URL, "on-behalf")

	requestError := client.ValidateDomainAuthentication(context.TODO(), "123")

	if requestError.Err != nil {
		t.Errorf("ValidateDomainAuthentication() got = %v, want %v", requestError, "error")
	}
}

func TestClient_ValidateDomainAuthentication_ShouldErrorForErrorResponseCode(t *testing.T) {
	teardown := setup()
	defer teardown()
	mux.HandleFunc("/whitelabel/domains/123/validate", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"valid":true}`))
	})
	client := sendgrid.NewClient("api-key", server.URL, "on-behalf")

	requestError := client.ValidateDomainAuthentication(context.TODO(), "123")

	if requestError.Err == nil {
		t.Errorf("ValidateDomainAuthentication() got = %v, want %v", requestError, "error")
	}
}

func TestClient_ValidateDomainAuthentication_ShouldErrorForNon200WithoutHTTPError(t *testing.T) {
	teardown := setup()
	defer teardown()
	mux.HandleFunc("/whitelabel/domains/123/validate", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// 201 Created is not expected for validation — should be treated as error
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{}`))
	})
	client := sendgrid.NewClient("api-key", server.URL, "on-behalf")

	requestError := client.ValidateDomainAuthentication(context.TODO(), "123")

	if requestError.Err == nil {
		t.Error("ValidateDomainAuthentication() expected error for non-200 status, got nil")
	}
	if requestError.StatusCode != http.StatusCreated {
		t.Errorf("ValidateDomainAuthentication() StatusCode = %d, want %d", requestError.StatusCode, http.StatusCreated)
	}
}

func TestClient_ValidateDomainAuthentication_EmptyID(t *testing.T) {
	client := sendgrid.NewClient("api-key", "http://localhost", "")

	requestError := client.ValidateDomainAuthentication(context.Background(), "")

	if requestError.Err == nil {
		t.Fatal("ValidateDomainAuthentication() expected error for empty ID, got nil")
	}
}

func TestClient_ValidateDomainAuthentication_ShouldErrorForResponseBodySayingValidFalse(t *testing.T) {
	teardown := setup()
	defer teardown()
	mux.HandleFunc("/whitelabel/domains/123/validate", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"valid":false}`))
	})
	client := sendgrid.NewClient("api-key", server.URL, "on-behalf")

	requestError := client.ValidateDomainAuthentication(context.Background(), "123")

	if requestError.Err == nil {
		t.Errorf("ValidateDomainAuthentication() got = %v, want %v", requestError, "error")
	}
	errMsg := sendgrid.ErrDomainAuthenticationValidationFailed.Error()
	if !errors.Is(requestError.Err, sendgrid.ErrDomainAuthenticationValidationFailed) {
		t.Errorf("ValidateDomainAuthentication() got = %v, want wrapped validation failed error", requestError.Err)
	}
	if !strings.Contains(requestError.Err.Error(), errMsg) {
		t.Errorf("ValidateDomainAuthentication() got = %v, want message containing %v", requestError.Err.Error(),
			errMsg)
	}
}

// The call without options keeps the signature and the request body it has
// always had.
func TestClient_CreateDomainAuthentication_WithoutOptions(t *testing.T) {
	teardown := setup()
	defer teardown()

	var body string

	mux.HandleFunc("/whitelabel/domains", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":123,"domain":"example.com"}`))
	})
	client := sendgrid.NewClient("api-key", server.URL, "")

	auth, reqErr := client.CreateDomainAuthentication(
		context.Background(), "example.com", "em", []string{"192.0.2.10"}, true, true, true, "s1")

	if reqErr.Err != nil {
		t.Fatalf("unexpected error: %v", reqErr.Err)
	}
	if auth.ID != 123 {
		t.Errorf("unexpected domain: %+v", auth)
	}

	for _, want := range []string{
		`"domain":"example.com"`, `"subdomain":"em"`, `"ips":["192.0.2.10"]`, `"custom_spf":true`,
		`"default":true`, `"automatic_security":true`, `"custom_dkim_selector":"s1"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("request body = %s, want it to contain %s", body, want)
		}
	}

	if strings.Contains(body, "region") {
		t.Errorf("request body carries a region that was not set: %s", body)
	}
}

func TestClient_CreateDomainAuthentication_Region(t *testing.T) {
	tests := []struct {
		name       string
		region     string
		wantRegion string
	}{
		{"eu", "eu", `"region":"eu"`},
		// An unset region must stay out of the request, as it always has.
		{"unset", "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			teardown := setup()
			defer teardown()

			var body string

			mux.HandleFunc("/whitelabel/domains", func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				body = string(raw)
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"id":123,"domain":"example.com","region":"eu"}`))
			})
			client := sendgrid.NewClient("api-key", server.URL, "")

			auth, reqErr := client.CreateDomainAuthenticationWithOptions(context.Background(),
				sendgrid.CreateDomainAuthenticationOptions{
					Domain: "example.com", Subdomain: "em", AutomaticSecurity: true, Region: tt.region,
				})

			if reqErr.Err != nil {
				t.Fatalf("unexpected error: %v", reqErr.Err)
			}
			if tt.wantRegion == "" && strings.Contains(body, "region") {
				t.Errorf("request body carries a region that was not set: %s", body)
			}
			if !strings.Contains(body, tt.wantRegion) {
				t.Errorf("request body = %s, want it to contain %s", body, tt.wantRegion)
			}
			if auth.Region != "eu" {
				t.Errorf("Region = %q, want the region the response reports", auth.Region)
			}
		})
	}
}
