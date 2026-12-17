---
page_title: "Provider: Berserk"
description: |-
  Manages the databases, tables, ingest pipelines and ingest tokens of a Berserk cluster.
---

# Berserk Provider

Manages the databases, tables, ingest pipelines and ingest tokens of a [Berserk](https://berserk.dev) cluster. It calls the cluster's gateway, the endpoint the `bzrk` CLI uses.

## Example Usage

```terraform
terraform {
  required_providers {
    berserk = {
      source = "berserkdb/berserk"
    }
  }
}

provider "berserk" {
  endpoint = "https://berserk.example.com"
}

resource "berserk_database" "app" {
  name = "app"
}

resource "berserk_table" "logs" {
  database_id = berserk_database.app.id
  name        = "logs"
  retention   = "30d"
}

resource "berserk_ingest_pipeline" "app" {
  name             = "app"
  default_table_id = berserk_table.logs.id
}

resource "berserk_ingest_token" "app" {
  name        = "app"
  pipeline_id = berserk_ingest_pipeline.app.id
}
```

## Authentication

The provider signs in with a service account's token. The account's role needs `ingest: [manage]`, and `databases` with `manage` on the databases it manages, as the `ingest-admin` role in [Access control](https://docs.bzrk.dev/security/access-control) has:

```yaml
roles:
  ingest-admin:
    ingest: [manage]
    databases:
      - names: ["*"]
        privileges: [manage]
```

Create the account and its token with the `bzrk` CLI:

```shell
bzrk service-account create terraform --display-name "Terraform"
bzrk service-account set-access terraform --role ingest-admin
bzrk service-account token create terraform ci --expires 365d
```

Pass the token in the `BZRK_BEARER_TOKEN` environment variable rather than in the configuration.

## Managed by

Berserk records a manager for each database, table, ingest pipeline and ingest token: the provider's `managed_by`, `terraform` unless set. Berserk's UI and the `bzrk` CLI show it beside the object, and the UI warns that a change made there can be overwritten. When more than one configuration manages objects in a cluster, name each one:

```terraform
provider "berserk" {
  managed_by = "terraform:github.com/acme/infra"
}
```

- **Create:** an object gets the manager when it is created.
- **Import:** an imported object gets it at the first `apply` after the import. The plan shows it as a change to `managed_by`.
- **Changes in Berserk:** when Berserk records another manager or none, as after `bzrk database release`, the plan records the manager again. A plan that replaces another manager warns, since two configurations that manage one object undo each other's changes.
- **Destroy:** a destroyed object keeps its manager. One brought back with `bzrk database restore` names this configuration until it is imported again or released.

To stop managing an object and keep it, remove it from the state with a `removed` block or `terraform state rm`, then release it, such as with `bzrk database release app`.

Berserk's own objects, such as the database `system`, cannot be imported: Berserk refuses any change to them.

## Schema

### Optional

- `endpoint` (String) The gateway's URL, the one the `bzrk` CLI uses, such as `https://berserk.example.com`. A path after the host, such as a tenant's, is kept. An `http://` URL sends the token unencrypted: use one only inside the cluster's network. Defaults to the `BZRK_ENDPOINT` environment variable.
- `managed_by` (String) The manager Berserk records for each object this configuration creates or imports. Berserk's UI and the `bzrk` CLI show it beside the object. Name the configuration, such as `terraform:github.com/acme/infra`: 1 to 256 bytes without control characters. Defaults to `terraform`.
- `token` (String, Sensitive) A service account token (`bz_sp_…`). Defaults to the `BZRK_BEARER_TOKEN` environment variable.
