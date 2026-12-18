---
page_title: "berserk_table Resource - berserk"
subcategory: ""
description: |-
  A table in a database.
---

# berserk_table (Resource)

A table in a database.

Destroying a table deletes it with a restore window, as `bzrk table delete` does without `--immediate`. A table that a view or an ingest pipeline uses is refused. The name stays taken in its database until Berserk purges the table, at least 7 days later: a plan that creates a table of the same name there fails, including one that replaces the table under its own name, such as with `-replace`.

## Example Usage

```terraform
resource "berserk_table" "logs" {
  database_id = berserk_database.app.id
  name        = "logs"
  retention   = "30d"
}
```

## Schema

### Required

- `database_id` (String) The id of the table's database. Changing it replaces the table.
- `name` (String) The table's name: letters, digits and `_`, unique in its database ignoring case. Changing the case of A to Z keeps the table. A table cannot be renamed, so any other change replaces it, and a change in the case of other letters is refused. A new name must be known when planning.

### Optional

- `description` (String) Free text shown with the table, at most 2000 characters.
- `retention` (String) How long the table keeps its data, such as `30d`, `12h` or `7d 12h` (units `s`, `m`, `h`, `d`, `w`). Unset, no retention is configured.

### Read-Only

- `id` (String) The table's id.
- `managed_by` (String) The manager Berserk records for the table: the provider's `managed_by`. When Berserk records another manager or none, as after an import or `bzrk table release`, the plan records it again.

## Import

Import a table as `<database>/<table>`, each a name or an id:

```terraform
import {
  to = berserk_table.logs
  id = "app/logs"
}
```

The first `apply` after the import records the provider's `managed_by` as the table's manager.
