# Oracle Object Storage Setup

**English** · [Русский](ru/ORACLE.md)

Claudy runs in `local` mode by default and does not require Oracle Cloud. If you want to use `object` or `hybrid` mode with Oracle Cloud Object Storage (OCI), follow one of the two authentication options below.

## Option A: Instance Principal (Oracle Cloud VM)

Recommended when Claudy runs on an Oracle Cloud Compute instance (such as Always Free E2.1.Micro or A1.Flex):

1. Create a **Dynamic Group** in OCI IAM matching your compute instance OCID or compartment.
2. Add an IAM Policy granting object management and bucket discovery:
   ```text
   Allow dynamic-group <your-group> to manage objects in compartment <your-compartment>
   Allow dynamic-group <your-group> to read buckets in compartment <your-compartment>
   Allow dynamic-group <your-group> to read compartments in tenancy
   ```
3. In `.env` or the Setup Wizard, choose `OCI_AUTH_MODE=instance_principal`.

## Option B: OCI Config / API Key (External VPS)

Recommended when Claudy runs on any non-Oracle Linux VPS:

1. Generate an API Key in your OCI user profile and save the private key and config under the `claudy` service user's home directory (`/var/lib/claudy/.oci/config` and `/var/lib/claudy/.oci/oci_api_key.pem`, owned by `claudy:claudy`, `chmod 600`).
2. Configure `.env` (or the Setup Wizard):
   ```env
   STORAGE_MODE=hybrid
   OCI_AUTH_MODE=config
   OCI_CONFIG_FILE=/var/lib/claudy/.oci/config
   OCI_CONFIG_PROFILE=DEFAULT
   OCI_REGION=eu-frankfurt-1
   OCI_SCREENSHOTS_BUCKET=screenshots
   OCI_VIDEOS_BUCKET=videos
   ```

## Bucket Discovery & Permissions

- If your IAM policy permits `read compartments` and `read buckets`, Claudy automatically lists available compartments and buckets in the Setup Wizard.
- If permissions are restricted to specific buckets, enter bucket names manually and click **Test Read/Write** to verify access.

> [!IMPORTANT]
> Claudy never creates, modifies, or deletes OCI buckets, IAM Policies, or Lifecycle Rules. If an OCI bucket has an active Lifecycle auto-delete rule, Claudy displays a warning in the admin panel because OCI lifecycle deletion can override pinned files.
