---
page_title: "berserk_ingest_token Resource - berserk"
subcategory: ""
description: |-
  An ingest token: senders present it with the data they send.
---

# berserk_ingest_token (Resource)

An ingest token: senders present it with the data they send. Its ingest pipeline decides which table each event goes to.

Berserk returns the token only when it is created. It is kept in the state, so protect the state like the token itself. Destroying a token deletes it with a restore window; until the window ends, the name stays taken.

## Example Usage

```terraform
resource "berserk_ingest_token" "app" {
  name        = "app"
  pipeline_id = berserk_ingest_pipeline.app.id
}

output "ingest_token" {
  value     = berserk_ingest_token.app.token
  sensitive = true
}
```

## Schema

### Required

- `name` (String) The token's name, with at least one letter or digit, unique in the cluster ignoring case. Changing the case of A to Z keeps the token. A token cannot be renamed, so any other change replaces it, and with it the token value; a change in the case of other letters is refused.
- `pipeline_id` (String) The id of the ingest pipeline that routes the data sent with the token. Changing it keeps the token value.

### Read-Only

- `created_at` (String) When the token was created.
- `id` (String) The token's id.
- `managed_by` (String) The manager Berserk records for the ingest token: the provider's `managed_by`. When Berserk records another manager or none, as after an import or `bzrk ingest-token release`, the plan records it again.
- `token` (String, Sensitive) The token value senders present. Empty after an import: Berserk returns it only when the token is created.
- `token_hint` (String) The last four characters of the token value.

## Import

Import a token by its name or id. The imported token has no `token` value:

```terraform
import {
  to = berserk_ingest_token.app
  id = "app"
}
```

The first `apply` after the import records the provider's `managed_by` as the token's manager.
