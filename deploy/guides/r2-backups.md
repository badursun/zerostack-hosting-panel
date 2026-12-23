# Backing up to Cloudflare R2

The panel stores daily backups of your sites and the panel's database in a private bucket. Cloudflare R2 is one
S3-compatible storage it can use; the same *Storage* form also accepts other S3-compatible services.

## What you need

- A Cloudflare account with R2 enabled (an R2 subscription).
- A private R2 bucket. Keep it private; do not enable public access.
- An R2 API token with the **Object Read & Write** permission, limited to that bucket, and its **Access Key ID** and
  **Secret Access Key**. The secret is shown only once when the token is created.
- Your Cloudflare account ID for the storage address.
- The panel page *Settings > Backups*.
- A safe place outside this server for the storage details and `ZEROSTACK_SECRET_KEY`. As the panel warns: *Keep
  these storage details and ZEROSTACK_SECRET_KEY in a safe place outside this server. Site files and the site list
  are stored unencrypted in backups (the site list includes the site owners' e-mail addresses). Secrets (passwords
  and keys in settings) and the database backup are encrypted; they cannot be read without ZEROSTACK_SECRET_KEY.
  Keep the bucket to yourself.*

**What is encrypted in the bucket.** Keep these storage details and `ZEROSTACK_SECRET_KEY` in a safe place outside
this server. Site files and the site list are stored unencrypted in backups; the site list includes the site owners'
e-mail addresses. Secrets (passwords and keys in settings) and the database backup are encrypted; they cannot be
read without `ZEROSTACK_SECRET_KEY`. Keep the bucket to yourself.

## Steps

### 1. Create the bucket at Cloudflare R2

1. In the Cloudflare dashboard go to **Storage & databases > R2 > Overview** (the R2 object storage page).
2. Select **Create bucket**.
3. Enter a bucket name, for example `zerostack-backups`. Bucket names can contain only lowercase letters (a-z), numbers
   (0-9) and hyphens (-), must be 3 to 63 characters long and cannot begin or end with a hyphen.
4. Under **Location**, leave **None** selected to let R2 choose automatically, or choose a region from the list. If you
   choose a jurisdiction, remember it: the storage address must use the matching jurisdiction endpoint (see below).
5. Select **Create bucket**. Buckets are private by default; do not turn on public access for the backup bucket.

### 2. Create the R2 API token

1. On the **R2 object storage** page, find the **Account Details** section and select **Manage** next to **API Tokens**.
2. Choose **Create Account API token** or **Create User API token**.
3. Under **Permissions** choose **Object Read & Write**.
4. Under the bucket scope, limit the token to the bucket you created (not all buckets). This gives the panel only the
   access it needs for its own backups.
5. Create the token, then copy **Access Key ID** and **Secret Access Key** at once. The Secret Access Key is not shown
   again.
6. Note the storage address. It is `https://<ACCOUNT_ID>.r2.cloudflarestorage.com`, with `<ACCOUNT_ID>` replaced by your
   Cloudflare account ID. If the bucket was created in the European Union, FedRAMP or United States jurisdiction, use the
   matching jurisdiction endpoint instead (`https://<ACCOUNT_ID>.eu.r2.cloudflarestorage.com`,
   `.fedramp.` or `.us.`).

### 3. Connect the storage in the panel

1. Open *Settings > Backups*. Under *Storage* select *Connect storage* (if no storage is connected the card says *No
   storage connected, so nothing is backed up yet.*).
2. Fill in the *Connect storage* sheet:
   - *Address (S3 API)*: `https://<ACCOUNT_ID>.r2.cloudflarestorage.com` with your account ID. The hint shows an example:
     *As R2 shows it, e.g. https://ACCOUNT.r2.cloudflarestorage.com*. If the address already ends with the bucket, you may
     leave *Bucket* empty.
   - *Bucket*: the bucket name, for example `zerostack-backups`.
   - *Access Key ID*: the Access Key ID from the R2 token.
   - *Secret Access Key*: the Secret Access Key from the R2 token. It is stored encrypted and never shown again.
   - *More options*: leave *Folder* as `zerostack` (only this folder of the bucket is used) and *Region* as `auto` (R2's
     region), unless you need another folder or region.
3. Select *Test and connect*. While testing the button shows *Testing…*. The panel first checks the keys by
   writing, listing, reading and deleting a small test object under the folder. Only when that succeeds does it save the
   settings; the sheet closes and the panel shows *Storage connected.*

## How to know it is connected

- The *Storage* card shows the connected *Address (S3 API)*, *Bucket* and *Folder*, with *Change* and *Disconnect storage*
  buttons.
- A *Daily backup* card appears with the schedule (*Every day at …* and how many backups are kept) and the *Back up now*
  button; while a backup runs it shows *Backing up…*. *Last backup* shows the latest run and its state (*Done*, *Running*,
  *Failed* or *Interrupted*), and *Restore points* lists the points that can be restored once the first backup has run.
- If the storage was set in the installation's environment file instead of the panel, the card shows *The storage is set
  in the installation's environment file and cannot be changed here.* and the panel only shows them.
- The storage details and `ZEROSTACK_SECRET_KEY` are needed to read encrypted secrets and the database backup on another
  server; keep them safe outside this server.

## Common errors and fixes

- *The storage refused the keys. They need read and write permission for this bucket.* — The token is missing **Object Read
  & Write**, is scoped to a different bucket, the Access Key ID or Secret Access Key is wrong, or the storage address
  belongs to another account. Create or correct the R2 token with **Object Read & Write** for this bucket, then enter both
  keys again and select *Test and connect*. When changing an existing storage without typing the Secret Access Key, the
  stored secret is only sent to the same address and Access Key ID; re-enter the secret if you change either.
- *This bucket does not exist.* — Check *Bucket* for a typo, check that the address uses the right account ID, and check the
  jurisdiction: a bucket created in a jurisdiction must use that jurisdiction's endpoint. If the address includes the
  bucket at the end, *Bucket* may be left empty or equal to it.
- *Check the address, bucket, folder and both keys.* — One of the fields is not valid: the address must be a full
  `https://` URL (plain `http://` is only allowed on a local or private network), the bucket name must follow the bucket rules, the
  folder may contain letters, digits, `-` and `_` separated by `/`, and both keys must be filled in. Correct the field and
  try again.
- *The backup storage cannot be reached.* — The server could not reach the address. Check the address spelling, that the
  server has outbound HTTPS and DNS access, and that a firewall or proxy is not blocking the R2 endpoint. Wait and try
  again if Cloudflare or the network had a temporary problem.
- *The storage is set in the installation's environment file and cannot be changed here.* — Backups are configured with
  `ZEROSTACK_S3_*` values in the installation's environment file; the panel only shows them. Change the environment
  configuration on the server if the storage must change.
- If the storage connects but a backup run ends *Failed*, open its error details. Messages such as *This bucket does not
  exist.* or *The storage refused the keys. They need read and write permission for this bucket.* point to the bucket or
  token above; *The backup storage cannot be reached.* points to the network or endpoint. Correct the storage and select
  *Back up now* again.

## How to remove it

1. In *Settings > Backups*, on the *Storage* card select *Disconnect storage*.
2. In the *Disconnect storage* dialog, type the bucket name into the *Type … to confirm* field and select *Disconnect
   storage*. As the dialog says: *Backups stop. What is already in the bucket stays there.* The panel deletes the stored
   settings and keys and the card shows *Connect storage* again.
3. The files already in the bucket are not deleted by the panel. To remove the R2 token, open **R2 object storage** →
   **Account Details** → **Manage** next to **API Tokens** and remove the token there. To delete the bucket, empty its
   objects first and then delete it in Cloudflare. Keep any backups you still need, and remember that restoring them on
   another server also needs the storage details and `ZEROSTACK_SECRET_KEY`.
