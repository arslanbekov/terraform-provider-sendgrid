# A link branding of the parent account. It must be validated before it can be
# assigned to a subuser.
resource "sendgrid_link_branding" "main" {
  domain    = "mycompany.com"
  subdomain = "links"
}

resource "sendgrid_subuser" "team" {
  username = "team-a"
  email    = "team-a@example.com"
  password = var.subuser_password
  ips      = ["192.0.2.10"]
}

# Assign the parent's validated link branding to the subuser, so the subuser's
# tracked links use the parent's branded domain without new DNS records.
#
# The call is made by the parent account with the provider's API key and host.
# A subuser holds one assigned link branding through this resource; changing
# `link_id` replaces the association. Destroying the resource removes only the
# association it manages: a link branding assigned to the subuser outside
# Terraform in the meantime is left in place.
resource "sendgrid_link_branding_subuser" "team" {
  link_id  = sendgrid_link_branding.main.id
  username = sendgrid_subuser.team.username
}
