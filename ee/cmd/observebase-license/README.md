# Issue Enterprise licenses

`observebase-license` signs a license file for a customer.
The private key stays in AWS KMS, and this command only sends the text to sign.
It needs the AWS CLI, version 2, signed in to the account that holds the key.

## Why AWS KMS

A license carries one ML-DSA-87 signature, so the key store must support that algorithm.
AWS KMS makes such a key inside validated hardware and never exports it.
A YubiKey cannot take this role yet: in December 2026 its ML-DSA support is a public beta that Yubico does not offer for production.

A different key store needs only another implementation of `licensing.Signer`.

## Create the keys

Create two keys, one for paid licenses and one for trials, in an AWS account that runs nothing else.

1. Create the keys, and note the `KeyId` that each command prints:

   ```bash
   aws kms create-key --key-usage SIGN_VERIFY --key-spec ML_DSA_87 --description "License signing, paid"
   aws kms create-key --key-usage SIGN_VERIFY --key-spec ML_DSA_87 --description "License signing, trials"
   ```

2. Give each key an alias:

   ```bash
   aws kms create-alias --alias-name alias/license-2027-paid --target-key-id PAID_KEY_ID
   aws kms create-alias --alias-name alias/license-2027-trial --target-key-id TRIAL_KEY_ID
   ```

3. In the policy of each key, allow `kms:Sign` only to the role of the person who issues licenses, and require multi-factor sign-in for that role.
   No server and no CI job may hold it.
4. Print the public keys, from the `ee/` folder:

   ```bash
   go run ./cmd/observebase-license key -id 2027-paid -kms-key alias/license-2027-paid
   go run ./cmd/observebase-license key -id 2027-trial -trial -kms-key alias/license-2027-trial
   ```

   The command refuses a key with another key spec.
   The trial key signs licenses of at most 30 days, and only for features that have a trial.
5. Add both printed entries to `keys` in `ee/licensing/keys.json`, and release.

Only releases that hold an entry accept licenses from its key.
Keep an entry for as long as a license signed with it runs, because removing it stops that license at once.

## Issue a license

Run the command from the `ee/` folder of the oldest release that the customer may run:

```bash
go run ./cmd/observebase-license issue -key 2027-paid -kms-key alias/license-2027-paid \
  -customer "Acme" -accounts 250 -features workspaces,audit_record \
  -starts 2027-01-01 -ends 2028-01-01 -out acme-2027.json
```

Dates are midnight UTC, and the license stops at the start of the `-ends` day.
The command opens the signed license with the keys of its own release before it writes the file, and it never replaces a file.
Record the printed `license_id` with the customer, because withdrawing a license needs it.

The features are `workspaces`, `audit_record`, `saml`, `datasource_access` and `scim`.

`go run ./cmd/observebase-license show acme-2027.json` checks a file and prints its terms.

## Withdraw a license

Add its `license_id` to `license_ids` in `ee/licensing/refused.json`, and release.
An install that used the license keeps its workspaces and shows a notice.

## Replace a key that leaked

Create a new key, issue new licenses with it to every customer, and release with the new entry.
Then remove the old entry in a later release.
