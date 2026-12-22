# Connecting an SMTP server

SMTP sends the panel's e-mail through the outgoing mail server of your mail provider or relay: renewal reminders, owner
notices, form messages and test messages.

## What you need

- The outgoing SMTP settings from your mail provider: server name, port, encryption, and the user name and password if
  the server requires a login.
- A sender address the server allows, for example `ZeroStack <noreply@example.com>`. The domain should be allowed or
  verified at your provider; follow the provider's instructions for SPF and DKIM so messages are not refused or marked as
  spam.
- The panel page *Settings > E-mail*.

The panel supports three encryption choices on the *Encryption* field:

| Choice | What it means |
|---|---|
| *STARTTLS (usually 587)* | Connects on the port and upgrades the connection to TLS. |
| *TLS (usually 465)* | Connects over TLS immediately. |
| *None (only a server on this machine)* | Plain SMTP. Only allowed for a server on the same machine, such as `localhost`. |

The server certificate is always verified; there is no option to skip verification. A user name and password are only
accepted over an encrypted connection.

## Steps

1. From your mail provider's outgoing SMTP instructions collect the server name (for example `smtp.example.com`), port
   (usually `587` for STARTTLS or `465` for TLS), encryption, user name and password (if login is required), and a sender
   address the provider allows.
2. Open *Settings > E-mail*.
3. Under *Services* select *Add service* and choose *SMTP*.
4. Fill in the fields of the *SMTP* sheet:
   - *Server*: the host name only, for example `smtp.example.com`. A pasted `https://` prefix is removed; do not include a
     path.
   - *Port*: the provider's port. Changing *Encryption* selects the usual port for it while you have not entered a
     different one.
   - *Encryption*: *STARTTLS (usually 587)*, *TLS (usually 465)* or *None (only a server on this machine)*. The last
     choice is accepted only for a server on this machine and hides the login fields.
   - *User name* and *Password*: fill both if the server needs a login. The password is stored encrypted and never shown
     again. With *None* these fields are not shown and no password is sent.
   - *Sender*: an address or `Name <address>`, for example `ZeroStack <noreply@example.com>`. The domain should be allowed
     by the provider.
5. Select *Save*. A new service joins the sending order. With one service its row says *Tried first*; a second service
   says *Used if the one above does not work*. The row shows `server:port · sender`. *Switch off* pauses it without
   deleting it, *Edit* changes its settings or password, and the arrow button moves its place in the order.
6. Under *Reminders*, enter at least one address in *Recipients* (press Enter after each address; several can be pasted
   at once). Until an address is entered the panel says *No reminders are sent until you enter a recipient.*

## How to know it is connected

- The SMTP row appears under *Services* with the server, port, sender and its place in the order.
- Select *Test* on the SMTP row. The *Test SMTP* sheet opens. Enter the destination in *Send to* and select *Send test
  e-mail*. The test always goes through SMTP, whatever the sending order is.
- *Accepted by the service* means the SMTP server accepted the message for delivery. The panel adds: *Look in your inbox,
  also in the spam folder.* The final delivery still depends on your provider and the receiver; check the spam folder if
  it does not arrive.
- *Refused*, *Failed for now* or *Uncertain* appears when the test did not succeed; the reason and the server's answer are
  shown below the status. See the next section.
- A test only checks the connection. Reminders are sent for sites with an end date when recipients and a sending service
  are set and one of the reminder days is reached.

## Common errors and fixes

- *Check the server name.* — *Server* must be a host name such as `smtp.example.com`, not an address with a path or
  spaces.
- *Check the port.* — Enter a port between 1 and 65535, usually `587` for *STARTTLS (usually 587)* or `465` for *TLS (usually
  465)*.
- *Without encryption only a server on this machine can be used.* — *None (only a server on this machine)* is accepted
  only for `localhost`, `127.0.0.1`, `::1` or a `*.localhost` host. For a server on another machine choose STARTTLS or
  TLS.
- *A password is only sent over an encrypted connection.* / *Enter the SMTP user name.* / *Enter the SMTP password.* —
  With STARTTLS or TLS, enter both the user name and password if the server requires login, or leave both empty for an
  unauthenticated relay.
- *Enter the sender as an address or Name <address>.* — Correct *Sender*. Use an address or `Name <address>`, for example
  `ZeroStack <noreply@example.com>` or `noreply@example.com`.
- *Refused* — The server rejected the login or the message. Usual causes are a wrong user name or password, an app
  password being required instead of the account password, or a sender address the server does not allow. Correct the
  credentials or sender (check the mail provider's help) and select *Test* again.
- *Failed for now* — A temporary refusal or a connection problem. Check that the server name and port are right for the
  chosen encryption, that the server offers STARTTLS when you chose it, that its certificate is valid and trusted, and
  that the machine can reach the server on that port. Then select *Test* again. The panel retries temporary failures for
  queued reminders.
- *Uncertain* — The connection ended after the message was sent, so the server may have accepted it. An SMTP message whose
  result is uncertain is not sent again automatically; check the inbox and the spam folder before testing again.
- *Too many tests. Try again in N seconds.* — The panel limits how often a test e-mail can be sent. Wait the number of
  seconds it shows and select *Send test e-mail* again.
- No message in the inbox — Check the spam folder and your provider's sent-mail or log view if it has one. Make sure the
  sender domain is allowed and has the SPF and DKIM records your provider asks for, and that the SMTP server is not only
  an internal or test relay.

## How to remove it

1. In *Settings > E-mail*, find the SMTP row under *Services* and select *Remove*.
2. Confirm with *Remove* in the *Remove SMTP* dialog. Its settings and password are deleted from the panel. If SMTP was
   sending, the other service takes over; without another service no e-mail is sent. To pause without deleting, use
   *Switch off* instead.
3. At your mail provider, delete the outgoing SMTP credentials or app password if you no longer need them. Deleting the
   credentials there alone stops sending until valid credentials are added in the panel.
