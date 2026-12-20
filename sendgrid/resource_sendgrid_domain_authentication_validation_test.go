package sendgrid_test

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/resource"
)

// A domain under example.com cannot be validated: its DNS records cannot be
// published. The resource must report the records SendGrid could not find, and
// leave nothing behind.
func TestAccSendgridDomainAuthenticationValidationBasic(t *testing.T) {
	domain := "test-" + acctest.RandString(10) + ".example.com"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { testAccPreCheck(t) },
		ProviderFactories: testAccProviderFactories,
		CheckDestroy:      testAccCheckSendgridDomainAuthenticationDestroy,
		Steps: []resource.TestStep{
			{
				Config:      testAccCheckSendgridDomainAuthenticationValidationConfigBasic(domain),
				ExpectError: regexp.MustCompile(`domain authentication validation failed`),
			},
		},
	})
}

func testAccCheckSendgridDomainAuthenticationValidationConfigBasic(domain string) string {
	return fmt.Sprintf(`
resource "sendgrid_domain_authentication" "test" {
	domain             = "%s"
	is_default = false
	automatic_security = false
}

resource "sendgrid_domain_authentication_validation" "this" {
  domain_authentication_id = sendgrid_domain_authentication.test.id
}
`, domain)
}
