package sendgrid_test

import (
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/arslanbekov/terraform-provider-sendgrid/sendgrid"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

var testAccProviderFactories map[string]func() (*schema.Provider, error)

var testAccProvider *schema.Provider

func init() {
	testAccProvider = sendgrid.Provider()
	testAccProviderFactories = map[string]func() (*schema.Provider, error){
		"sendgrid": func() (*schema.Provider, error) { return testAccProvider, nil },
	}
}

func TestProvider(t *testing.T) {
	if err := sendgrid.Provider().InternalValidate(); err != nil {
		t.Fatalf("err: %s", err)
	}
}

func TestProvider_impl(t *testing.T) {
	_ = sendgrid.Provider()
}

func testAccPreCheck(t *testing.T) {
	t.Helper()

	if err := os.Getenv("SENDGRID_API_KEY"); err == "" {
		t.Fatal("SENDGRID_API_KEY must be set for acceptance tests")
	}
}

// hclList renders strings as an HCL list: ["a", "b"].
func hclList(values []string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = strconv.Quote(v)
	}

	return "[" + strings.Join(quoted, ", ") + "]"
}

// testAccPreCheckAPI skips the test when the account cannot use an API: SendGrid
// answers 403 for a feature the plan or the API key does not include, such as
// SSO or subusers on some plans. A key SendGrid does not accept at all fails the
// test instead: that is a broken setup, not a missing feature.
func testAccPreCheckAPI(t *testing.T, path string) {
	t.Helper()
	testAccPreCheck(t)

	if status := testAccAPIStatus(t, "/scopes"); status == http.StatusUnauthorized || status == http.StatusForbidden {
		t.Fatalf("SendGrid does not accept SENDGRID_API_KEY (HTTP %d on /scopes)", status)
	}

	switch status := testAccAPIStatus(t, path); status {
	case http.StatusUnauthorized:
		t.Fatalf("SendGrid does not accept SENDGRID_API_KEY for %s (HTTP 401)", path)
	case http.StatusForbidden:
		t.Skipf("the account or API key cannot use %s (HTTP 403)", path)
	}
}

// testAccAPIStatus returns the status SendGrid answers a GET of path with.
func testAccAPIStatus(t *testing.T, path string) int {
	t.Helper()

	host := os.Getenv("SENDGRID_HOST")
	if host == "" {
		host = "https://api.sendgrid.com"
	}

	req, err := http.NewRequest(http.MethodGet, strings.TrimSuffix(host, "/")+"/v3"+path, nil)
	if err != nil {
		t.Fatalf("building the request for %s: %s", path, err)
	}

	req.Header.Set("Authorization", "Bearer "+os.Getenv("SENDGRID_API_KEY"))

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("checking access to %s: %s", path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	return resp.StatusCode
}

// testAccPreCheckEnv skips the test unless the variable is set, and returns it.
// Some tests need something an account does not have by default, such as a
// dedicated IP or a validated authenticated domain.
func testAccPreCheckEnv(t *testing.T, name, what string) string {
	t.Helper()

	value := os.Getenv(name)
	if value == "" {
		t.Skipf("set %s to %s to run this test", name, what)
	}

	return value
}

// testAccAccountIP returns an IP address of the account for tests that assign
// one: SendGrid only accepts the account's own IPs, so these tests run only
// when SENDGRID_ACC_IP names one.
func testAccAccountIP(t *testing.T) string {
	t.Helper()

	return testAccPreCheckEnv(t, "SENDGRID_ACC_IP", "an IP address of the account")
}

// testAccSubuserIP returns the IP that tests give the subusers they create. It
// also skips the test when the plan does not allow subusers.
func testAccSubuserIP(t *testing.T) string {
	t.Helper()

	ip := testAccAccountIP(t)
	testAccPreCheckAPI(t, "/subusers")

	return ip
}

// testAccParseDomain returns the domain under which tests create inbound parse
// hostnames. SendGrid accepts a parse hostname only under a domain the account
// has authenticated, so these tests run only when SENDGRID_ACC_PARSE_DOMAIN
// names one.
func testAccParseDomain(t *testing.T) string {
	t.Helper()

	return testAccPreCheckEnv(t, "SENDGRID_ACC_PARSE_DOMAIN", "a domain authenticated in the account")
}
