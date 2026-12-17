---
page_title: "berserk_table Data Source - berserk"
subcategory: ""
description: |-
  Looks up a table by name in a database.
---

# berserk_table (Data Source)

Looks up a table by name in a database.

## Example Usage

```terraform
data "berserk_table" "logs" {
  database_id = data.berserk_database.default.id
  name        = "logs"
}
```

## Schema

### Required

- `database_id` (String) The id of the table's database.
- `name` (String) The table's name, compared ignoring the case of A to Z.

### Read-Only

- `description` (String) The table's description.
- `id` (String) The table's id.
- `retention` (String) How long the table keeps its data, in days, hours, minutes and seconds, such as `30d` or `7d 12h`. Null when no retention is configured.
