---
page_title: "berserk_database Data Source - berserk"
subcategory: ""
description: |-
  Looks up a database by name.
---

# berserk_database (Data Source)

Looks up a database by name, such as one Berserk created or one managed elsewhere.

## Example Usage

```terraform
data "berserk_database" "default" {
  name = "default"
}
```

## Schema

### Required

- `name` (String) The database's name, compared ignoring the case of A to Z.

### Read-Only

- `description` (String) The database's description.
- `id` (String) The database's id.
