package sendgrid

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

func TestSuppressRegionDiff(t *testing.T) {
	tests := []struct {
		name     string
		id       string
		old      string
		new      string
		suppress bool
	}{
		{"same region", "456", "eu", "eu", true},
		{"us and global are one region", "456", "global", "us", true},
		{"global and us are one region", "456", "us", "global", true},
		{"different region", "456", "global", "eu", false},
		{"different region, us spelling", "456", "us", "eu", false},
		{"existing resource with no region in state", "456", "", "eu", true},
		{"new resource", "", "", "eu", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := resourceSendgridLinkBranding().TestResourceData()
			d.SetId(tt.id)

			if got := suppressRegionDiff("region", tt.old, tt.new, d); got != tt.suppress {
				t.Errorf("suppressRegionDiff(%q, %q) = %v, want %v", tt.old, tt.new, got, tt.suppress)
			}
		})
	}
}

// planResource runs the provider's plan for one resource: state is what a
// refresh left behind (nil for a resource that does not exist yet), config is
// what the user wrote.
func planResource(
	t *testing.T,
	r *schema.Resource,
	state map[string]string,
	config map[string]interface{},
) *terraform.InstanceDiff {
	t.Helper()

	var instanceState *terraform.InstanceState
	if state != nil {
		instanceState = &terraform.InstanceState{ID: state["id"], Attributes: state}
	}

	diff, err := r.Diff(context.Background(), instanceState, terraform.NewResourceConfigRaw(config), nil)
	if err != nil {
		t.Fatalf("Diff() returned unexpected error: %v", err)
	}

	return diff
}

// refreshedLinkBranding is the state of an existing link branding after a
// refresh; region and auto_ssl are left out when SendGrid did not report them.
func refreshedLinkBranding(region, autoSSL string) map[string]string {
	state := map[string]string{
		"id": "456", "domain": "example.com", "subdomain": "click", "username": "parent",
		"is_default": "false", "valid": "true", "dns.#": "0",
		"auto_ssl_available": "false",
	}
	if region != "" {
		state["region"] = region
	}
	if autoSSL != "" {
		state["auto_ssl"] = autoSSL
	}

	return state
}

func requiresReplacement(diff *terraform.InstanceDiff) bool {
	return diff != nil && diff.RequiresNew()
}

func hasChanges(diff *terraform.InstanceDiff) bool {
	return diff != nil && !diff.Empty()
}

func TestLinkBrandingPlan_Region(t *testing.T) {
	r := resourceSendgridLinkBranding()
	config := func(region string) map[string]interface{} {
		return map[string]interface{}{"domain": "example.com", "subdomain": "click", "region": region}
	}
	state := func(region string) map[string]string {
		return refreshedLinkBranding(region, "false")
	}

	t.Run("new link sends the region", func(t *testing.T) {
		diff := planResource(t, r, nil, config("eu"))

		if diff == nil || diff.Attributes["region"] == nil || diff.Attributes["region"].New != "eu" {
			t.Fatalf("plan should set region to eu, got %+v", diff)
		}
	})

	t.Run("existing link with no region in state is never replaced", func(t *testing.T) {
		if diff := planResource(t, r, state(""), config("eu")); hasChanges(diff) {
			t.Errorf("plan should be empty, got %+v", diff)
		}
	})

	// The region of such a link is not compared, but once the link is replaced
	// for another reason, the new one must be created in the region asked for.
	t.Run("a replacement for another reason sends the region", func(t *testing.T) {
		moved := map[string]interface{}{"domain": "other.example.com", "subdomain": "click", "region": "eu"}
		diff := planResource(t, r, state(""), moved)

		if !requiresReplacement(diff) || diff.Attributes["region"] == nil || diff.Attributes["region"].New != "eu" {
			t.Errorf("plan should replace the link branding and carry region = eu, got %+v", diff)
		}
	})

	t.Run("us in config matches global from the API", func(t *testing.T) {
		if diff := planResource(t, r, state("global"), config("us")); hasChanges(diff) {
			t.Errorf("plan should be empty, got %+v", diff)
		}
	})

	t.Run("a different region replaces the link", func(t *testing.T) {
		if diff := planResource(t, r, state("global"), config("eu")); !requiresReplacement(diff) {
			t.Errorf("plan should replace the link branding, got %+v", diff)
		}
	})

	t.Run("region left out of config follows the API", func(t *testing.T) {
		diff := planResource(t, r, state("eu"), map[string]interface{}{"domain": "example.com", "subdomain": "click"})
		if hasChanges(diff) {
			t.Errorf("plan should be empty, got %+v", diff)
		}
	})
}

func TestLinkBrandingPlan_AutoSSL(t *testing.T) {
	r := resourceSendgridLinkBranding()
	state := func(autoSSL string) map[string]string {
		return refreshedLinkBranding("global", autoSSL)
	}
	base := map[string]interface{}{"domain": "example.com", "subdomain": "click"}
	withAutoSSL := map[string]interface{}{"domain": "example.com", "subdomain": "click", "auto_ssl": true}

	t.Run("turning auto_ssl on replaces the link", func(t *testing.T) {
		if diff := planResource(t, r, state("false"), withAutoSSL); !requiresReplacement(diff) {
			t.Errorf("plan should replace the link branding, got %+v", diff)
		}
	})

	t.Run("auto_ssl already on", func(t *testing.T) {
		if diff := planResource(t, r, state("true"), withAutoSSL); hasChanges(diff) {
			t.Errorf("plan should be empty, got %+v", diff)
		}
	})

	t.Run("auto_ssl left out of config follows the API", func(t *testing.T) {
		if diff := planResource(t, r, state("true"), base); hasChanges(diff) {
			t.Errorf("plan should be empty, got %+v", diff)
		}
	})

	// A link branding made by an earlier provider version, or imported, has no
	// auto_ssl in state when SendGrid does not report it on read.
	withoutAutoSSL := map[string]interface{}{"domain": "example.com", "subdomain": "click", "auto_ssl": false}

	t.Run("auto_ssl = false keeps a link with no auto_ssl in state", func(t *testing.T) {
		if diff := planResource(t, r, state(""), withoutAutoSSL); hasChanges(diff) {
			t.Errorf("plan should be empty, got %+v", diff)
		}
	})

	t.Run("auto_ssl = true replaces a link with no auto_ssl in state", func(t *testing.T) {
		if diff := planResource(t, r, state(""), withAutoSSL); !requiresReplacement(diff) {
			t.Errorf("plan should replace the link branding, got %+v", diff)
		}
	})

	t.Run("turning auto_ssl off replaces the link", func(t *testing.T) {
		if diff := planResource(t, r, state("true"), withoutAutoSSL); !requiresReplacement(diff) {
			t.Errorf("plan should replace the link branding, got %+v", diff)
		}
	})

	t.Run("new link with auto_ssl = false", func(t *testing.T) {
		diff := planResource(t, r, nil, withoutAutoSSL)
		if diff == nil || diff.Attributes["auto_ssl"] == nil || diff.Attributes["auto_ssl"].New != "false" {
			t.Errorf("plan should create the link branding with auto_ssl = false, got %+v", diff)
		}
	})
}

func TestDomainAuthenticationPlan_Region(t *testing.T) {
	r := resourceSendgridDomainAuthentication()
	config := map[string]interface{}{
		"domain": "example.com", "subdomain": "em", "automatic_security": true, "region": "eu",
	}
	state := func(region string) map[string]string {
		s := map[string]string{
			"id": "123", "domain": "example.com", "subdomain": "em", "username": "parent",
			"ips.#": "0", "custom_spf": "false", "is_default": "false", "automatic_security": "true",
			"valid": "true", "dns.#": "0",
		}
		if region != "" {
			s["region"] = region
		}

		return s
	}

	t.Run("existing domain with no region in state is never replaced", func(t *testing.T) {
		if diff := planResource(t, r, state(""), config); hasChanges(diff) {
			t.Errorf("plan should be empty, got %+v", diff)
		}
	})

	t.Run("a different region replaces the domain", func(t *testing.T) {
		if diff := planResource(t, r, state("global"), config); !requiresReplacement(diff) {
			t.Errorf("plan should replace the domain, got %+v", diff)
		}
	})

	t.Run("us is not a domain authentication region", func(t *testing.T) {
		if _, errs := r.Schema["region"].ValidateFunc("us", "region"); len(errs) == 0 {
			t.Error("region = us should be rejected for domain authentication")
		}
	})
}
