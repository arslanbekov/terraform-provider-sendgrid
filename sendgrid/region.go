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
//   - the default region asked of an existing resource whose region is not in
//     state. SendGrid does not document the region in its responses, and
//     neither an import nor a state written by an earlier provider version has
//     it. SendGrid creates a resource in the default region unless told
//     otherwise, so that is where such a resource is as far as anyone can tell.
//
// Any other region asked of such a resource is a real difference. The provider
// cannot confirm that the resource is there, and a region is a data residency
// requirement: dropping it in silence would report "no changes" for a resource
// that is in the wrong place. The plan replaces the resource instead.
func suppressRegionDiff(_, oldValue, newValue string, d *schema.ResourceData) bool {
	if oldValue == "" && d.Id() != "" {
		return normalizeRegion(newValue) == regionGlobal
	}

	return normalizeRegion(oldValue) == normalizeRegion(newValue)
}
