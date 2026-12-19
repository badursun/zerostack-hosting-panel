# Connecting Resend

Resend sends the panel's e-mail through its API: renewal reminders, owner notices, form messages and test messages. The
messages go out from an address at a domain you have verified at Resend.

## What you need

- A Resend account and a domain or subdomain you own whose DNS records you can edit (for example `example.com`).
- An API key with sending access. You can restrict it to the domain you send from.
- A sender address at the verified domain, for example `ZeroStack <noreply@example.com>`. Any address at the verified
  domain works; it does not have to be a mailbox, but an address that can receive replies is best.
- The panel page *Settings > E-mail*.

## Steps

### 1. Verify the domain at Resend

1. In the Resend dashboard open the **Domains** page and select **Add Domain**.
2. Enter your domain or subdomain, for example `example.com`, choose a region and add it.
3. Open the domain's **Records** tab and add every record it shows at your DNS provider. Copy the names, types and values
   exactly as Resend shows them. If a record is a CNAME, do not turn on proxying (the orange cloud in Cloudflare) for it.
4. Wait for Resend to verify the domain. It usually takes about 15 minutes once the records are in place and can take
   longer while DNS spreads (up to 72 hours). If it is still not verified after 72 hours, select **Restart verification**.
5. If you verified a subdomain such as `notifications.example.com`, the sender address must be at that subdomain, not at
   `example.com`.

Resend requires a verified domain for sending. You do not need to create an e-mail address or a sender identity: any
address at the verified domain can be used in the sender field. A DMARC record is not required to start, but Resend
recommends adding one for deliverability.

### 2. Create the API key at Resend

1. Open the **API keys** page in the Resend dashboard and select **Create API Key**.
2. Give the key a name, for example `ZeroStack`. Under permission choose **Sending access**. If you want, restrict the key
   to the domain you verified.
3. Create the key and copy it at once: the key is shown only once.
4. You can change the key name, permission or domain later with **More options** → **Edit API key**. The key value itself
   is never shown again there.

### 3. Add Resend in the panel

1. Open *Settings > E-mail*.
2. Under *Services* select *Add service* and choose *Resend*.
3. Paste the key into *API key*. It is stored encrypted and never shown again. The hint says: *Create an API key with
   sending access at resend.com.*
4. In *Sender* enter an address at your verified domain, for example `ZeroStack <noreply@example.com>`. The hint says: *The
   address's domain must be verified at Resend.*
5. Select *Save*. A new service joins the sending order. With one service its row says *Tried first*; a second service
   says *Used if the one above does not work*. *Switch off* pauses a service without deleting it, *Edit* changes its
   settings or key, and the arrow button moves its place in the order.
6. Under *Reminders*, enter at least one address in *Recipients* (press Enter after each address; several can be pasted
   at once). Until an address is entered the panel says *No reminders are sent until you enter a recipient.*

## How to know it is connected

- The Resend row appears under *Services* with your sender and its place in the order.
- Select *Test* on the Resend row. The *Test Resend* sheet opens. Enter the destination in *Send to* and select *Send test
  e-mail*. The test always goes through Resend, whatever the sending order is.
- *Accepted by the service* means Resend accepted the message. The panel adds: *Look in your inbox, also in the spam
  folder.* A message accepted by Resend can still be delayed or refused later during delivery; check the spam folder and
  the **Emails** Dashboard page at Resend if it does not arrive.
- *Refused*, *Failed for now* or *Uncertain* appears when the test did not succeed; the reason is shown below the status.
  See the next section.
- The Resend row's *Send test e-mail* only tests the connection. Reminders are sent for sites with an end date when the
  recipients and sending service are set and one of the reminder days is reached.

## Common errors and fixes

- *Enter the sender as an address or Name <address>.* — Correct *Sender*. Use an address or `Name <address>`, for example
  `ZeroStack <noreply@example.com>` or `noreply@example.com`.
- *Refused* with a message about the domain not being verified or a domain mismatch — Verify the domain in the **Domains**
  page, add every record from its **Records** tab, and make sure *Sender* uses an address at that verified domain (or the
  verified subdomain). Then select *Test* again.
- *Refused* with an authentication error — The API key is wrong, deleted or lacks sending access. Create a new key with
  **Sending access** at Resend, select *Edit* on the Resend row, paste the new key into *API key* and select *Save*. If the
  key is restricted to a domain, that domain must match the sender's domain.
- *Failed for now* — A temporary problem at Resend or the network, including rate limits and server errors. Wait and
  select *Test* again. Reminder messages that can be retried are tried again by the panel.
- *Uncertain* — The connection ended after the request was sent, so Resend may have accepted the message. It is not sent
  again automatically; check the inbox, the spam folder and the Resend **Emails** Dashboard page before testing again.
- *Too many tests. Try again in N seconds.* — The panel limits how often a test e-mail can be sent. Wait the number of
  seconds it shows and select *Send test e-mail* again.
- No message in the inbox — Look in the spam folder, then at the **Emails** Dashboard page in Resend. Check that the DNS
  records from the **Records** tab were added exactly and that *Sender* uses the verified domain. A DMARC record is
  recommended by Resend and helps delivery.

## How to remove it

1. In *Settings > E-mail*, find the Resend row under *Services* and select *Remove*.
2. Confirm with *Remove* in the *Remove Resend* dialog. Its settings and key are deleted from the panel. If Resend was
   sending, the other service takes over; without another service no e-mail is sent. To pause without deleting, use
   *Switch off* instead.
3. To revoke the key at Resend, open the **API keys** page, select **More options** on the key and choose **Remove API
   key**. Deleting the key in Resend alone stops sending until a new key is added in the panel. The verified domain stays
   in your Resend account; remove or keep it there as you prefer.
