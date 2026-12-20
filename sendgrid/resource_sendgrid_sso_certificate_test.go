package sendgrid_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"testing"
	"time"

	provider "github.com/arslanbekov/terraform-provider-sendgrid/sendgrid"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/resource"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

func TestAccSendgridSSOCertificateBasic(t *testing.T) {
	name := "terraform-sso-cert-" + acctest.RandString(10)
	certificate := generateTestCertificate(t)

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { testAccPreCheckAPI(t, "/sso/integrations") },
		ProviderFactories: testAccProviderFactories,
		CheckDestroy:      testAccCheckSendgridSSOCertificateDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccCheckSendgridSSOCertificateConfig(name, certificate),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckSendgridSSOCertificateExists("sendgrid_sso_certificate.test"),
					resource.TestCheckResourceAttrPair(
						"sendgrid_sso_certificate.test", "integration_id", "sendgrid_sso_integration.test", "id"),
				),
			},
		},
	})
}

func TestAccSendgridSSOCertificateUpdate(t *testing.T) {
	name := "terraform-sso-cert-update-" + acctest.RandString(10)
	certificate := generateTestCertificate(t)
	renewed := generateTestCertificate(t)

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { testAccPreCheckAPI(t, "/sso/integrations") },
		ProviderFactories: testAccProviderFactories,
		CheckDestroy:      testAccCheckSendgridSSOCertificateDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccCheckSendgridSSOCertificateConfig(name, certificate),
				Check:  testAccCheckSendgridSSOCertificateServes("sendgrid_sso_certificate.test", certificate),
			},
			{
				Config: testAccCheckSendgridSSOCertificateConfig(name, renewed),
				Check:  testAccCheckSendgridSSOCertificateServes("sendgrid_sso_certificate.test", renewed),
			},
		},
	})
}

func testAccCheckSendgridSSOCertificateDestroy(s *terraform.State) error {
	config := testAccProvider.Meta().(*provider.Config)
	c := config.NewClient("")

	for _, rs := range s.RootModule().Resources {
		if rs.Type != "sendgrid_sso_certificate" {
			continue
		}

		certificateID := rs.Primary.ID

		_, err := c.ReadSSOCertificate(context.Background(), certificateID)
		if err.StatusCode != http.StatusNotFound {
			return fmt.Errorf("SSO certificate still exists: %s", certificateID)
		}
	}

	return nil
}

// generateTestCertificate returns a freshly made self-signed certificate in PEM:
// SendGrid parses the certificate it is given.
func generateTestCertificate(t *testing.T) string {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generating a key: %s", err)
	}

	template := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: "terraform-acc-test.example.com"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("creating a certificate: %s", err)
	}

	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func testAccCheckSendgridSSOCertificateConfig(name, certificate string) string {
	return fmt.Sprintf(`
resource "sendgrid_sso_integration" "test" {
  name        = "%s"
  enabled     = false
  entity_id   = "https://%s.example.com"
  signin_url  = "https://%s.example.com/sso"
  signout_url = "https://%s.example.com/logout"
}

resource "sendgrid_sso_certificate" "test" {
  integration_id     = sendgrid_sso_integration.test.id
  public_certificate = <<EOT
%sEOT
}
`, name, name, name, name, certificate)
}

func testAccCheckSendgridSSOCertificateExists(n string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[n]
		if !ok {
			return fmt.Errorf("Not found: %s", n)
		}

		if rs.Primary.ID == "" {
			return fmt.Errorf("No SSO certificate ID set")
		}

		return nil
	}
}

// testAccCheckSendgridSSOCertificateServes checks that SendGrid itself serves
// the given certificate, not only that state holds a certificate.
func testAccCheckSendgridSSOCertificateServes(n, certificate string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[n]
		if !ok || rs.Primary.ID == "" {
			return fmt.Errorf("Not found: %s", n)
		}

		config := testAccProvider.Meta().(*provider.Config)

		served, err := config.NewClient("").ReadSSOCertificate(context.Background(), rs.Primary.ID)
		if err.Err != nil {
			return fmt.Errorf("reading SSO certificate %s: %w", rs.Primary.ID, err.Err)
		}

		if pemBody(served.PublicCertificate) != pemBody(certificate) {
			return fmt.Errorf("SendGrid serves another certificate for %s", rs.Primary.ID)
		}

		return nil
	}
}

// pemBody is the base64 body of a PEM certificate, without the armor lines and
// whitespace, which SendGrid may not keep as sent.
func pemBody(certificate string) string {
	var body strings.Builder

	for _, line := range strings.Split(certificate, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "-----") {
			body.WriteString(line)
		}
	}

	return body.String()
}
