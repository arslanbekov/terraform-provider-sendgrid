package sendgrid

import (
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

const (
	// regionGlobal is SendGrid's default region. Its API also spells it "us",
	// depending on the endpoint and the document describing it.
	regionGlobal = "global"
	regionUS     = "us"
	regionEU     = "eu"
)

func normalizeRegion(region string) string {
	if region == regionUS {
		return regionGlobal
	}

	return region
}

// suppressRegionDiff keeps a `region` argument from replacing a resource for no
// reason. The region is fixed at creation, so the argument forces a
// replacement, and two differences are not real ones:
//
//   - "us" and "global" name the same region;
//   - an existing resource whose region is not in state. SendGrid does not
//     document the region in its responses, and neither an import nor a state
//     written by an earlier provider version has it. Replacing a working
//     resource over a region nobody knows would be destructive; use
//     `terraform apply -replace` to move one on purpose.
func suppressRegionDiff(_, oldValue, newValue string, d *schema.ResourceData) bool {
	if oldValue == "" && d.Id() != "" {
		return true
	}

	return normalizeRegion(oldValue) == normalizeRegion(newValue)
}
