#!/bin/bash

# Import by authenticated domain ID and subuser username
terraform import sendgrid_domain_authentication_subuser.team 12345/team-a

# Or by subuser username alone, when the subuser has exactly one domain. With
# several domains the import fails and lists the IDs to choose from.
terraform import sendgrid_domain_authentication_subuser.team team-a
