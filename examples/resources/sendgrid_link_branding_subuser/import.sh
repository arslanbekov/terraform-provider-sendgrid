#!/bin/bash

# Import by link branding ID and subuser username; the link branding must be the one assigned to the subuser
terraform import sendgrid_link_branding_subuser.team 12345/team-a

# Or by subuser username alone; the link branding ID is read from the API
terraform import sendgrid_link_branding_subuser.team team-a
