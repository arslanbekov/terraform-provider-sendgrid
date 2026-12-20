package sendgrid_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	provider "github.com/arslanbekov/terraform-provider-sendgrid/sendgrid"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/resource"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

func TestAccSendgridAPIKeyBasic(t *testing.T) {
	name := "terraform-api-key-" + acctest.RandString(10)
	scopes := []string{"mail.send", "sender_verification_eligible"}

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { testAccPreCheck(t) },
		ProviderFactories: testAccProviderFactories,
		CheckDestroy:      testAccCheckSendgridAPIKeyDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccCheckSendgridAPIKeyConfigBasic(name, scopes),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckSendgridAPIKeyExists("sendgrid_api_key.new"),
				),
			},
		},
	})
}

// Both styles of configuration converge: one that lists the scopes SendGrid
// attaches on its own, as configurations written around the old drift do, and
// one that leaves them out. Each step fails on a non-empty plan after apply.
func TestAccSendgridAPIKeyAutomaticScopes(t *testing.T) {
	name := "terraform-api-key-" + acctest.RandString(10)

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { testAccPreCheck(t) },
		ProviderFactories: testAccProviderFactories,
		CheckDestroy:      testAccCheckSendgridAPIKeyDestroy,
		Steps: []resource.TestStep{
			{
				// sender_verification_legacy is attached on some accounts only,
				// so the test lists the automatic scope every account returns.
				Config: testAccCheckSendgridAPIKeyConfigBasic(name, []string{
					"mail.send", "2fa_required", "sender_verification_eligible",
				}),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckSendgridAPIKeyExists("sendgrid_api_key.new"),
					resource.TestCheckResourceAttr("sendgrid_api_key.new", "scopes.#", "3"),
				),
			},
			{
				Config: testAccCheckSendgridAPIKeyConfigBasic(name, []string{"mail.send"}),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("sendgrid_api_key.new", "scopes.#", "1"),
				),
			},
		},
	})
}

// A rename keeps the key's permissions: SendGrid still serves the same scopes
// after the update, and the plan stays empty.
func TestAccSendgridAPIKeyRename(t *testing.T) {
	name := "terraform-api-key-" + acctest.RandString(10)
	scopes := []string{"mail.send", "templates.read"}

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { testAccPreCheck(t) },
		ProviderFactories: testAccProviderFactories,
		CheckDestroy:      testAccCheckSendgridAPIKeyDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccCheckSendgridAPIKeyConfigBasic(name, scopes),
				Check:  testAccCheckSendgridAPIKeyServesScopes("sendgrid_api_key.new", scopes),
			},
			{
				Config: testAccCheckSendgridAPIKeyConfigBasic(name+"-renamed", scopes),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("sendgrid_api_key.new", "name", name+"-renamed"),
					testAccCheckSendgridAPIKeyServesScopes("sendgrid_api_key.new", scopes),
				),
			},
		},
	})
}

// testAccCheckSendgridAPIKeyServesScopes checks the scopes SendGrid serves for
// the key, not the ones in state, which the provider filters.
func testAccCheckSendgridAPIKeyServesScopes(n string, want []string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[n]
		if !ok {
			return fmt.Errorf("not found: %s", n)
		}

		c := testAccProvider.Meta().(*provider.Config).NewClient("")
		key, err := c.ReadAPIKey(context.Background(), rs.Primary.ID)
		if err.Err != nil {
			return fmt.Errorf("reading api key %s: %w", rs.Primary.ID, err.Err)
		}

		for _, scope := range want {
			found := false
			for _, served := range key.Scopes {
				if served == scope {
					found = true

					break
				}
			}
			if !found {
				return fmt.Errorf("SendGrid serves scopes %v for api key %s, missing %s", key.Scopes, rs.Primary.ID, scope)
			}
		}

		return nil
	}
}

func testAccCheckSendgridAPIKeyDestroy(s *terraform.State) error {
	config := testAccProvider.Meta().(*provider.Config)
	c := config.NewClient("")

	for _, rs := range s.RootModule().Resources {
		if rs.Type != "sendgrid_api_key" {
			continue
		}

		apiKeyID := rs.Primary.ID

		ctx := context.Background()
		if _, err := c.ReadAPIKey(ctx, apiKeyID); err.StatusCode != http.StatusNotFound {
			return fmt.Errorf("api key still exists: %s", apiKeyID)
		}
	}

	return nil
}

func testAccCheckSendgridAPIKeyConfigBasic(name string, scopes []string) string {
	return fmt.Sprintf(`
resource "sendgrid_api_key" "new" {
  name   = "%s"
  scopes = %s
}
`, name, hclList(scopes))
}

func testAccCheckSendgridAPIKeyExists(n string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[n]

		if !ok {
			return fmt.Errorf("Not found: %s", n)
		}

		if rs.Primary.ID == "" {
			return fmt.Errorf("No apiKeyID set")
		}

		return nil
	}
}

// Test creating an API key on behalf of a subuser using sub_user_on_behalf_of
func TestAccSendgridAPIKeyOnBehalfOf(t *testing.T) {
	username := "terraform-subuser-" + acctest.RandString(10)
	email := username + "@example.com"
	password := "TerraformTest123!"
	keyName := "terraform-api-key-onbehalf-" + acctest.RandString(10)
	ip := testAccSubuserIP(t)

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { testAccPreCheck(t) },
		ProviderFactories: testAccProviderFactories,
		CheckDestroy:      testAccCheckSendgridAPIKeyDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccCheckSendgridAPIKeyConfigOnBehalfOf(username, email, password, ip, keyName),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckSendgridAPIKeyExists("sendgrid_api_key.onbehalf"),
					resource.TestCheckResourceAttr("sendgrid_api_key.onbehalf", "sub_user_on_behalf_of", username),
				),
			},
		},
	})
}

func testAccCheckSendgridAPIKeyConfigOnBehalfOf(username, email, password, ip, keyName string) string {
	return fmt.Sprintf(`
resource "sendgrid_subuser" "sub" {
  username = "%s"
  email    = "%s"
  password = "%s"
  ips      = ["%s"]
}

resource "sendgrid_api_key" "onbehalf" {
  name                  = "%s"
  sub_user_on_behalf_of = sendgrid_subuser.sub.username
  scopes                = ["mail.send", "sender_verification_eligible"]
}
`, username, email, password, ip, keyName)
}
