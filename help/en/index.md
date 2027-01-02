# What do you want to do?

Find your task and follow its link. Each one is explained step by step, with the names you see in the panel.

## Start

- [Install ZeroStack on a server](getting-started.md#install)
- [Create the administrator](getting-started.md#administrator)
- [Go through the first steps again](getting-started.md#first-steps)
- [Use it next to an existing Caddy or Traefik](getting-started.md#existing-web-server)
- [See which sites need attention](overview.md#health)
- [See how many requests my sites get](overview.md#traffic)

## Put a site online

- [Create a site from a ZIP file](sites.md#create-zip)
- [Create a site from a ZIP at a web address](sites.md#create-url)
- [Create a site from a Git repository](git.md#create-from-git)
- [Move a site that is live elsewhere](move.md#move-site)
- [Keep the old addresses of a moved site working](move.md#old-addresses)
- [Bring in many sites at once](sites.md#import-many)

## Change a site

- [Change a text on a page](content.md#edit)
- [Upload, rename or delete files](content.md#files)
- [Replace the whole site](content.md#replace)
- [Look at a site before its domain points here](content.md#preview)
- [Send an old address to a new page](content.md#redirects)
- [Tell the site agent what should change](agent.md#change-a-site)

## Go back to an earlier state

- [Go back to an earlier release](content.md#roll-back)
- [Restore a site from a backup](backups.md#restore-site)
- [Bring back a deleted site](backups.md#restore-deleted)
- [Restore everything on a new server](backups.md#new-server)

## Domains, www and SSL

- [Point a domain to this server](domains.md#point-domain)
- [Make www work too](domains.md#www)
- [Add a subdomain or a second domain](domains.md#add-address)
- [Move a site to another domain](domains.md#change-domain)
- [Get the SSL certificate](domains.md#certificate)

## Cloudflare

- [Connect a Cloudflare account](cloudflare.md#connect)
- [Correct DNS records from the panel](cloudflare.md#fix-dns)
- [Clear the cache after a change](cloudflare.md#clear-cache)
- [Protect a site that is under attack](cloudflare.md#under-attack)
- [Turn bot protection on or off](cloudflare.md#bots)
- [Create a server certificate](cloudflare.md#server-certificate)

## Forms and e-mail

- [Get a contact form's messages by e-mail](forms.md#receive)
- [Add a contact form to a page](forms.md#add-form)
- [Find a message that did not arrive](forms.md#messages)
- [Stop spam with Turnstile](forms.md#turnstile)
- [Send e-mail with Resend](mail.md#resend)
- [Send e-mail with my own mail server (SMTP)](mail.md#smtp)
- [See which e-mails were sent](mail.md#log)

## Customers and dates

- [Extend a site by a year](sites.md#extend)
- [Get a reminder before a site expires](mail.md#reminders)
- [Tell the site's owner that it will expire](sites.md#owner-notice)
- [Suspend a site, and bring it back](sites.md#suspend)
- [Put a site in maintenance](sites.md#maintenance)
- [Change the page visitors see meanwhile](settings.md#holding-page)
- [Delete a site](sites.md#delete)

## Make a site faster

- [Find what makes a site slow or broken](performance.md#analyze)
- [Make downloads smaller](performance.md#optimize)
- [Turn pictures into WebP](performance.md#webp)
- [Minify the code](performance.md#minify)
- [Test how much the server can take](performance.md#load-test)

## Backups and updates

- [Back up every day to Cloudflare R2 or other S3 storage](backups.md#connect-storage)
- [Back up now](backups.md#back-up-now)
- [Copy the secret key to a safe place](backups.md#secret-key)
- [Change the secret key](backups.md#change-key)
- [Install a new version](updates.md#update)
- [Find out why an update did not finish](updates.md#failed)

## Security

- [Turn on two-factor sign-in](security.md#two-factor)
- [Change the password](security.md#password)
- [Sign out other browsers](security.md#sessions)
- [See who changed what](security.md#audit-log)
- [Get back in after losing the password or the phone](security.md#forgotten-password)

## Git and AI

- [Connect a GitHub or GitLab account](git.md#connect-account)
- [Publish on every push](git.md#publish-on-push)
- [Add an AI provider (Anthropic, OpenAI, OpenCode Go)](agent.md#provider)
- [Limit what the agent may spend](agent.md#limits)
- [Connect Claude Code, Claude Desktop or Cursor](mcp.md#connect-client)
- [Approve an AI client's changes before they go live](mcp.md#confirm)

## The panel itself

- [Change the language of the panel or the public pages](settings.md#language)
- [Change colours, contrast or dark mode](settings.md#appearance)
- [Show my contact details to customers](settings.md#contact-details)
- [Look up the server's addresses and limits](settings.md#server)

## Something is wrong

- [Find a problem by what the panel says](troubleshooting.md)
- [Look up a word](glossary.md)

## All chapters

- [Getting started](getting-started.md): Install ZeroStack, create the administrator, go through the first steps.
- [Overview and the menus](overview.md): What the first page, the side menu and the sites list tell you.
- [Sites](sites.md): Create, import, rename, suspend and delete sites; dates and owner notices.
- [Moving a site here](move.md): Bring a site that is live elsewhere, also a dynamic one, as static files, and keep its old addresses working.
- [Files, preview and releases](content.md): Change what a site shows, look at it first, and go back when it was a mistake.
- [Domains, DNS and SSL](domains.md): Addresses of a site, www, the DNS records they need and their certificates.
- [Cloudflare](cloudflare.md): Connect an account to correct DNS, clear the cache and protect a site.
- [Performance](performance.md): Analyze a site, make it smaller and test the server.
- [Forms](forms.md): Receive the messages of a site's contact form by e-mail.
- [E-mail](mail.md): The services that send the panel's mail, reminders and the e-mail log.
- [Backups and the secret key](backups.md): Daily copies outside the server, bringing sites back, and the key they need.
- [Updates](updates.md): New versions, what changes, and what happens when an update fails.
- [Sign-in and security](security.md): Password, two-factor sign-in, sessions and the audit log.
- [Publish from Git](git.md): Connect GitHub or GitLab and publish a branch, also on every push.
- [Site agent](agent.md): Change a site in plain words; providers, models, limits and costs.
- [AI clients (MCP)](mcp.md): Let Claude Code, Cursor or another client work on your sites, within limits you set.
- [Panel settings](settings.md): Appearance, languages, contact details, the holding page and server facts.
- [Troubleshooting](troubleshooting.md): Find a problem by what the panel says.
- [Glossary](glossary.md): The words used in the panel, explained in one or two sentences.
