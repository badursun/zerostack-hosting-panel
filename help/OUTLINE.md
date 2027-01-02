# Help: chapter outline

The handbook that ships with the panel. `en/` and `tr/` hold the same chapters with the same anchors.
`index.md` is the start page. Until a chapter is written, its links lead nowhere; this list says what each must answer.

Every chapter has the same shape:

1. What it is for, in two or three sentences.
2. The tasks below, each as numbered steps with the exact names of the panel.
3. The options: every switch and field, what it changes and its default.
4. Limits and good to know.
5. When it goes wrong: links to the troubleshooting entries.

The glossary and the troubleshooting chapter are lists and do not follow that shape.

## Getting started (`getting-started.md`)

Install ZeroStack, create the administrator, go through the first steps.

- `#install` Install ZeroStack on a server
- `#administrator` Create the administrator
- `#first-steps` Go through the first steps again
- `#existing-web-server` Use it next to an existing Caddy or Traefik

Takes in: README.md (install), deploy/OPERATIONS.md (next to an existing web server, securing the server).

## Overview and the menus (`overview.md`)

What the first page, the side menu and the sites list tell you.

- `#health` See which sites need attention
- `#traffic` See how many requests my sites get

## Sites (`sites.md`)

Create, import, rename, suspend and delete sites; dates and owner notices.

- `#create-zip` Create a site from a ZIP file
- `#create-url` Create a site from a ZIP at a web address
- `#import-many` Bring in many sites at once
- `#extend` Extend a site by a year
- `#owner-notice` Tell the site's owner that it will expire
- `#suspend` Suspend a site, and bring it back
- `#maintenance` Put a site in maintenance
- `#delete` Delete a site

Takes in: deploy/OPERATIONS.md (bringing many sites in at once).

## Moving a site here (`move.md`)

Bring a site that is live elsewhere, also a dynamic one, as static files, and keep its old addresses working.

- `#move-site` Move a site that is live elsewhere
- `#old-addresses` Keep the old addresses of a moved site working

Takes in: the guide of the site export tool (tools/siteexport).

## Files, preview and releases (`content.md`)

Change what a site shows, look at it first, and go back when it was a mistake.

- `#edit` Change a text on a page
- `#files` Upload, rename or delete files
- `#replace` Replace the whole site
- `#preview` Look at a site before its domain points here
- `#redirects` Send an old address to a new page
- `#roll-back` Go back to an earlier release

## Domains, DNS and SSL (`domains.md`)

Addresses of a site, www, the DNS records they need and their certificates.

- `#point-domain` Point a domain to this server
- `#www` Make www work too
- `#add-address` Add a subdomain or a second domain
- `#change-domain` Move a site to another domain
- `#certificate` Get the SSL certificate

Takes in: deploy/TROUBLESHOOTING.md (no SSL certificate).

## Cloudflare (`cloudflare.md`)

Connect an account to correct DNS, clear the cache and protect a site.

- `#connect` Connect a Cloudflare account
- `#fix-dns` Correct DNS records from the panel
- `#clear-cache` Clear the cache after a change
- `#under-attack` Protect a site that is under attack
- `#bots` Turn bot protection on or off
- `#server-certificate` Create a server certificate

Takes in: deploy/guides/cloudflare-token.md.

## Performance (`performance.md`)

Analyze a site, make it smaller and test the server.

- `#analyze` Find what makes a site slow or broken
- `#optimize` Make downloads smaller
- `#webp` Turn pictures into WebP
- `#minify` Minify the code
- `#load-test` Test how much the server can take

## Forms (`forms.md`)

Receive the messages of a site's contact form by e-mail.

- `#receive` Get a contact form's messages by e-mail
- `#add-form` Add a contact form to a page
- `#messages` Find a message that did not arrive
- `#turnstile` Stop spam with Turnstile

Takes in: deploy/guides/contact-form.md.

## E-mail (`mail.md`)

The services that send the panel's mail, reminders and the e-mail log.

- `#resend` Send e-mail with Resend
- `#smtp` Send e-mail with my own mail server (SMTP)
- `#log` See which e-mails were sent
- `#reminders` Get a reminder before a site expires

Takes in: deploy/guides/resend.md, deploy/guides/smtp.md.

## Backups and the secret key (`backups.md`)

Daily copies outside the server, bringing sites back, and the key they need.

- `#restore-site` Restore a site from a backup
- `#restore-deleted` Bring back a deleted site
- `#new-server` Restore everything on a new server
- `#connect-storage` Back up every day to Cloudflare R2 or other S3 storage
- `#back-up-now` Back up now
- `#secret-key` Copy the secret key to a safe place
- `#change-key` Change the secret key

Takes in: deploy/guides/r2-backups.md, deploy/OPERATIONS.md (backups, after losing the server, secret key).

## Updates (`updates.md`)

New versions, what changes, and what happens when an update fails.

- `#update` Install a new version
- `#failed` Find out why an update did not finish

Takes in: deploy/OPERATIONS.md (updates), deploy/TROUBLESHOOTING.md.

## Sign-in and security (`security.md`)

Password, two-factor sign-in, sessions and the audit log.

- `#two-factor` Turn on two-factor sign-in
- `#password` Change the password
- `#sessions` Sign out other browsers
- `#audit-log` See who changed what
- `#forgotten-password` Get back in after losing the password or the phone

Takes in: deploy/OPERATIONS.md (forgotten password, lost authenticator app).

## Publish from Git (`git.md`)

Connect GitHub or GitLab and publish a branch, also on every push.

- `#create-from-git` Create a site from a Git repository
- `#connect-account` Connect a GitHub or GitLab account
- `#publish-on-push` Publish on every push

## Site agent (`agent.md`)

Change a site in plain words; providers, models, limits and costs.

- `#change-a-site` Tell the site agent what should change
- `#provider` Add an AI provider (Anthropic, OpenAI, OpenCode Go)
- `#limits` Limit what the agent may spend

## AI clients (MCP) (`mcp.md`)

Let Claude Code, Cursor or another client work on your sites, within limits you set.

- `#connect-client` Connect Claude Code, Claude Desktop or Cursor
- `#confirm` Approve an AI client's changes before they go live

Takes in: deploy/guides/mcp-stdio.md.

## Panel settings (`settings.md`)

Appearance, languages, contact details, the holding page and server facts.

- `#holding-page` Change the page visitors see meanwhile
- `#language` Change the language of the panel or the public pages
- `#appearance` Change colours, contrast or dark mode
- `#contact-details` Show my contact details to customers
- `#server` Look up the server's addresses and limits

Takes in: deploy/CONFIGURATION.md.

## Troubleshooting (`troubleshooting.md`)

Find a problem by what the panel says.

Takes in: deploy/TROUBLESHOOTING.md.

## Glossary (`glossary.md`)

The words used in the panel, explained in one or two sentences.
