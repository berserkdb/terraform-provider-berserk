---
page_title: "berserk_database Resource - berserk"
subcategory: ""
description: |-
  A database: a namespace for tables, views and functions.
---

# berserk_database (Resource)

A database: a namespace for tables, views and functions.

Destroying a database deletes it with a restore window, as `bzrk database delete` does without `--immediate`. A database that still has tables, views, lookup tables or functions is refused, and so is one whose tables an ingest pipeline routes to. The name stays taken until Berserk purges the database, at least 7 days later: a plan that creates a database of the same name fails, including one that replaces the database under its own name, such as with `-replace`.

## Example Usage

```terraform
resource "berserk_database" "app" {
  name        = "app"
  description = "Telemetry from the app's services."
}
```

## Schema

### Required

- `name` (String) The database's name: letters, digits and `_`, unique in the cluster ignoring case. Changing the case of A to Z keeps the database. A database cannot be renamed, so any other change replaces it, and a change in the case of other letters is refused. A new name must be known when planning.

### Optional

- `description` (String) Free text shown with the database, at most 2000 characters.

### Read-Only

- `id` (String) The database's id.
- `managed_by` (String) The manager Berserk records for the database: the provider's `managed_by`. When Berserk records another manager or none, as after an import or `bzrk database release`, the plan records it again.

## Import

Import a database by its name or id:

```terraform
import {
  to = berserk_database.app
  id = "app"
}
```

The first `apply` after the import records the provider's `managed_by` as the database's manager.
