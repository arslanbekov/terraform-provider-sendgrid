package sendgrid_test

import (
	"context"
	"fmt"
	"testing"

	provider "github.com/arslanbekov/terraform-provider-sendgrid/sendgrid"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/resource"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

func TestAccSendgridDomainAuthenticationBasic(t *testing.T) {
	domain := "test-" + acctest.RandString(10) + ".example.com"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { testAccPreCheck(t) },
		ProviderFactories: testAccProviderFactories,
		CheckDestroy:      testAccCheckSendgridDomainAuthenticationDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccCheckSendgridDomainAuthenticationConfigBasic(domain),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckSendgridDomainAuthenticationExists("sendgrid_domain_authentication.test"),
					resource.TestCheckResourceAttr("sendgrid_domain_authentication.test", "domain", domain),
					resource.TestCheckResourceAttr("sendgrid_domain_authentication.test", "is_default", "false"),
					resource.TestCheckResourceAttr("sendgrid_domain_authentication.test", "automatic_security", "false"),
				),
			},
		},
	})
}

func TestAccSendgridDomainAuthenticationCustomIPs(t *testing.T) {
	domain := "custom-" + acctest.RandString(10) + ".example.com"
	customIPs := []string{testAccAccountIP(t)}

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { testAccPreCheck(t) },
		ProviderFactories: testAccProviderFactories,
		CheckDestroy:      testAccCheckSendgridDomainAuthenticationDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccCheckSendgridDomainAuthenticationConfigCustomIPs(domain, customIPs),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckSendgridDomainAuthenticationExists("sendgrid_domain_authentication.custom"),
					resource.TestCheckResourceAttr("sendgrid_domain_authentication.custom", "domain", domain),
					resource.TestCheckResourceAttr("sendgrid_domain_authentication.custom", "ips.#", "1"),
				),
			},
		},
	})
}

func TestAccSendgridDomainAuthenticationWithRateLimiting(t *testing.T) {
	domain := "rate-limit-" + acctest.RandString(10) + ".example.com"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { testAccPreCheck(t) },
		ProviderFactories: testAccProviderFactories,
		CheckDestroy:      testAccCheckSendgridDomainAuthenticationDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccCheckSendgridDomainAuthenticationConfigWithTimeouts(domain),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckSendgridDomainAuthenticationExists("sendgrid_domain_authentication.rate_limit"),
					resource.TestCheckResourceAttr("sendgrid_domain_authentication.rate_limit", "domain", domain),
				),
			},
		},
	})
}

func testAccCheckSendgridDomainAuthenticationDestroy(s *terraform.State) error {
	config := testAccProvider.Meta().(*provider.Config)
	c := config.NewClient("")

	for _, rs := range s.RootModule().Resources {
		if rs.Type != "sendgrid_domain_authentication" {
			continue
		}

		domainID := rs.Primary.ID

		// SendGrid keeps answering a GET by ID for a deleted domain: only the
		// list tells whether it is gone.
		domains, err := c.ReadDomainAuthentications(context.Background(), "", false)
		if err.Err != nil {
			return err.Err
		}

		for _, domain := range domains {
			if fmt.Sprint(domain.ID) == domainID {
				return fmt.Errorf("domain authentication still exists: %s", domainID)
			}
		}
	}

	return nil
}

func testAccCheckSendgridDomainAuthenticationConfigBasic(domain string) string {
	return fmt.Sprintf(`
resource "sendgrid_domain_authentication" "test" {
	domain             = "%s"
	is_default = false
	automatic_security = false
}
`, domain)
}

func testAccCheckSendgridDomainAuthenticationConfigCustomIPs(domain string, customIPs []string) string {
	return fmt.Sprintf(`
resource "sendgrid_domain_authentication" "custom" {
	domain             = "%s"
	is_default = false
	automatic_security = false
	ips                = %s
}
`, domain, hclList(customIPs))
}

func testAccCheckSendgridDomainAuthenticationConfigWithTimeouts(domain string) string {
	return fmt.Sprintf(`
resource "sendgrid_domain_authentication" "rate_limit" {
	domain             = "%s"
	is_default = false
	automatic_security = false
}
`, domain)
}

func testAccCheckSendgridDomainAuthenticationExists(n string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[n]

		if !ok {
			return fmt.Errorf("Not found: %s", n)
		}

		if rs.Primary.ID == "" {
			return fmt.Errorf("No domain authentication ID set")
		}

		config := testAccProvider.Meta().(*provider.Config)
		c := config.NewClient("")
		ctx := context.Background()

		_, err := c.ReadDomainAuthentication(ctx, rs.Primary.ID)
		if err.Err != nil {
			return fmt.Errorf("domain authentication not found: %s", rs.Primary.ID)
		}

		return nil
	}
}

func TestAccCheckSendgridDomainAuthenticationOnBehalfOf(t *testing.T) {
	domain := "test-" + acctest.RandString(10) + ".example.com"
	username := "terraform-subuser-" + acctest.RandString(10)
	email := username + "@example.com"
	password := "TerraformTest123!"
	ip := testAccSubuserIP(t)

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { testAccPreCheck(t) },
		ProviderFactories: testAccProviderFactories,
		CheckDestroy:      testAccCheckSendgridDomainAuthenticationDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccCheckSendgridDomainAuthenticationConfigOnBehalfOf(username, email, password, ip, domain),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckSendgridDomainAuthenticationExists("sendgrid_domain_authentication.test"),
					resource.TestCheckResourceAttr("sendgrid_domain_authentication.test", "domain", domain),
					resource.TestCheckResourceAttr("sendgrid_domain_authentication.test", "is_default", "false"),
					resource.TestCheckResourceAttr("sendgrid_domain_authentication.test", "automatic_security", "false"),
				),
			},
		},
	})
}

func testAccCheckSendgridDomainAuthenticationConfigOnBehalfOf(username, email, password, ip, domain string) string {
	return fmt.Sprintf(`
resource "sendgrid_subuser" "sub" {
  username = "%s"
  email    = "%s"
  password = "%s"
  ips      = ["%s"]
}

resource "sendgrid_domain_authentication" "test" {
	domain                = "%s"
	sub_user_on_behalf_of = sendgrid_subuser.sub.username
	is_default = false
	automatic_security    = false
}
`, username, email, password, ip, domain)
}
