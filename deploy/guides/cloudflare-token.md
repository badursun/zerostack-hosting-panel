# Creating a Cloudflare API token

The panel uses a Cloudflare API token to find your domains, show their status, fix DNS records and clear the cache. Extra
permissions add server certificates, Under attack mode, bot protection and Cloudflare Turnstile for contact forms.

**Preview address and Cloudflare certificates.** ZeroStack's default preview host is one level below the panel host's
DNS zone (`panel.example.com` → `panel-preview.example.com`; zone apex `example.com` → `p.example.com`), so Cloudflare's
free universal certificate covers it. Keep an explicitly set preview host at that level too; a name two levels below the
zone fails the TLS handshake at Cloudflare.

## What you need

- A Cloudflare account with the domains (zones) you want the panel to manage added to it.
- Access to create an API token in that Cloudflare account.
- A place to keep the token while you copy it: Cloudflare shows it only once.
- The panel page *Settings > Cloudflare*.

Only the four required permissions below are needed for the account to connect. The optional lines turn on extra
features; you can add them to the token later without creating a new token.

## Steps

1. Open *Settings > Cloudflare* in the panel and select *Add account*. The *Add Cloudflare account* sheet opens.
2. Under *How to create the token*, select *Open the token form*. Cloudflare's token form opens with these Zone
   permissions already filled in:

   | Permission | Policy | What the panel uses it for |
   |---|---|---|
   | *Zone* → *Read* | Zone | *Finds your domains* |
   | *Zone Settings* → *Read* | Zone | *Shows the SSL mode* |
   | *DNS* → *Edit* | Zone | *Shows and corrects DNS records* |
   | *Cache Purge* → *Purge* | Zone | *Clears the cache* |
   | *SSL and Certificates* → *Edit* | Zone, optional | *Creates the server certificate* |

   The form fills Zone permissions only. It does not fill Account permissions such as Turnstile; add them in step 4.

   - If you open the form yourself instead: in Cloudflare select the profile icon at the top right, then **Settings** →
     **User settings** → **API credentials** → **API tokens** → **Create token** → **Start from scratch**, and choose
     **Start with a Zone policy**. Turnstile is an Account permission: add an Account policy with **Add more** as in
     step 4.
3. Add optional Zone permissions by hand. In the **Zone policy**, add only the lines you need:

   | Permission | Policy | What the panel uses it for |
   |---|---|---|
   | *Config Rules* → *Edit* | Zone, optional | *Turns on Under attack mode for this site* |
   | *Bot Management* → *Edit* | Zone, optional | *Turns bot protection on or off for the domain* |

   *SSL and Certificates → Edit* is already filled in by the link; add it too if you opened the form yourself.
4. Add an Account policy for Turnstile. In **Policies**, choose **Add more** → **Account** → **Turnstile** → **Edit**.
   Turnstile is account-level, so it cannot go in the Zone policy. Cloudflare's token template URL pre-fills only user
   permission keys and cannot pre-fill Account policies
   ([Cloudflare's token template documentation](https://developers.cloudflare.com/fundamentals/api/how-to/account-owned-token-template/)).

   | Permission | Policy | What the panel uses it for |
   |---|---|---|
   | *Turnstile* → *Edit* | Account, optional | *Sets up Cloudflare Turnstile for contact forms* |
5. Choose the zone scope, and the account scope if you added the Account policy. The token form link opens with
   **All accounts** and **All zones** preselected; change them:
   - Under the **Zone policy**, set **Zone Resources** to **Include** and choose only the zones the panel manages.
   - If you added the **Account policy** in step 4, set **Account Resources** to **Include** and choose only this
     account.

   Do not leave **All zones**, or **All accounts** when the Account policy is present, especially on an account shared
   with other people.
6. Give the token a name if you are creating it yourself, for example `ZeroStack`. You can set an expiry under **Token
   expiration** if you want; if a token has an expiry, the panel warns during its last 14 days and shows *Token expired*
   once it has passed. Then select **Continue to summary**, check the permissions, select **Create token** and copy the
   token at once. Cloudflare shows the token only once.
7. Back in the panel paste the token into *API token*. A complete pasted token connects immediately and opens *Permission
   check*. If you type the token by hand, fill *Label (optional)* with a name to recognise the account (for example
   `Production`) and select *Verify and connect*. The token is stored encrypted and never shown again.

The panel's token creation steps have an *I did this* box on each step. They are only a reminder: the token field
works without ticking them, and the boxes are remembered in this browser for this installation (never sent to the
server) until a token connects.

## How to know it is connected

- The panel shows *Cloudflare account connected.* and the account appears in the list under *Settings > Cloudflare* with
  its label, masked token, connection date and, if set, its expiry date. When more than five accounts are connected a
  *Filter accounts* field appears above the list.
- *Permission check* runs each permission line and shows its result. It tries the permissions on one of your zones and
  says *Tried on {zone}. Nothing was changed there.* Each line shows *OK*, *Missing*, *Reading works, editing untested* or
  *Not checked*.
- The check's verdict is *The token has what it needs.* when every required and optional permission works. If an optional
  line is missing the account is connected and the verdict says *Connected. {count} optional permissions are missing*; the
  features of that line do not work until it is added. If a required line is missing the verdict says *{count} permissions
  are missing*. *The token sees no domain* means the token's Zone policy covers no zone.
- The *Check* button on an account row opens *Permission check* again whenever you want; *Done* closes it.
- Once connected, the account is used for zone status and automatic cache purge for its zones, and the panel's Cloudflare
  features can use the permissions the token has.

## Common errors and fixes

- *The token sees no domain* — The Zone policy does not include the domains, or the token has no Zone policy. In the panel
  select *Edit the token* to open Cloudflare's API tokens page, open the token there, choose your domains in the Zone policy,
  save and return to the panel. Select *Check again*. If the domains are not in Cloudflare yet, add them there first.
- *{count} permissions are missing* — Look at the lines marked *Missing*. The message *What the marked lines are for does
  not work until then. Edit the token at Cloudflare, add them and save. The token stays the same; it is checked again when
  you come back here.* Add the missing line at Cloudflare (the four required lines are *Zone → Read*, *Zone Settings →
  Read*, *DNS → Edit*, *Cache Purge → Purge*; optional ones are listed above, with *Turnstile* under the Account policy),
  save the token and select *Check again* in the panel. The token value does not change; *Edit the token* opens
  Cloudflare's API tokens page, where you can open the token again if you need to edit it.
- *Connected. {count} optional permissions are missing* — The token works for the required features. Add the optional
  line you need (for example *Turnstile → Edit* under an Account policy via **Add more** → **Account** for forms, or
  *SSL and Certificates → Edit* for server certificates), save the token and select *Check again*.
- *Cloudflare refused the token. Check that it is a valid API token.* or *The Cloudflare token is inactive ({status}).* —
  The token was copied incompletely, is wrong, was revoked or is inactive. Create a new token in Cloudflare, copy it
  completely and add it in the panel. To replace an existing account, remove the old one from *Settings > Cloudflare* and
  add the new token with *Add account*.
- *Token expired* or *Token expires in N days* — The token has an expiry set in Cloudflare. Create a replacement token
  (or renew it in Cloudflare) and replace the account in the panel before the warning turns into *Token expired*; expired
  tokens are refused.
- *The token must not contain spaces or line breaks.* / *Enter an API token.* / *The token is too long.* — Paste the
  complete token without line breaks or surrounding spaces.
- *The label must be a single line.* / *The label can be at most 100 characters.* — Use one short line for *Label
  (optional)*, or leave it empty.
- *Cloudflare did not answer in time.* or *Cloudflare asked to wait; try again in N seconds.* — Cloudflare did not answer
  or rate-limited the check. Wait and select *Check again*.
- *No Cloudflare zone matched the site's domains.* — The site's domain's zone is not in a connected Cloudflare account, or
  the token is not scoped to that zone. Add the domain to Cloudflare or connect a token whose Zone policy includes it.
- *This Cloudflare plan does not allow purging by host name.* — The account's Cloudflare plan does not support clearing the
  cache for a single host name; clearing the cache fails on this plan. Other features that do not need that permission
  still work.
- *Cloudflare returned an error.* — Cloudflare answered with an error. Select *Check again* shortly; if it continues,
  check the API tokens page that the token still has the lines listed in the permission check.
- A required line shows *Not checked* or the verdict says *Connected, but not every permission could be checked* — Cloudflare
  gave no clear answer for that line. Select *Check again* shortly. The message *Cloudflare gave no clear answer for the
  marked lines. Try again shortly.* appears with this verdict.

## How to remove it

1. Open *Settings > Cloudflare* and select the bin button on the account's row (*Remove {label}*; with no label the masked
   token is used as its name).
2. In the *Remove account* dialog type the account's label (or its masked token if it has no label) into the *Type … to
   confirm* field and select *Remove account*. The panel shows *Cloudflare account removed.*
3. Cloudflare status and automatic cache purge stop for that account's zones. Cached copies already at Cloudflare stay
   until their normal expiry. The token is stored only in the panel; removing the account deletes it from the panel, but
   does not revoke it at Cloudflare. To revoke it, open the API tokens page in Cloudflare and delete that token there.
