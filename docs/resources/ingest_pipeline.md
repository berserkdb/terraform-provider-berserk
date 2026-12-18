---
page_title: "berserk_ingest_pipeline Resource - berserk"
subcategory: ""
description: |-
  An ingest pipeline: it decides which table each event sent with its ingest tokens goes to.
---

# berserk_ingest_pipeline (Resource)

An ingest pipeline: it decides which table each event sent with its ingest tokens goes to. An event goes to the table its signal is routed to, else to the default table. With field routing, an event goes to the table a field in it names.

Destroying a pipeline deletes it with a restore window, and one that an ingest token still points at is refused. The name stays taken until Berserk purges the pipeline, at least 7 days later: a plan that creates a pipeline of the same name fails, including one that replaces the pipeline under its own name, such as with `-replace`.

## Example Usage

```terraform
resource "berserk_ingest_pipeline" "app" {
  name             = "app"
  default_table_id = berserk_table.logs.id
  routes = {
    traces  = berserk_table.traces.id
    metrics = berserk_table.metrics.id
  }
  redact_secrets = true
}
```

## Schema

### Required

- `default_table_id` (String) The id of the table that gets every event no route or field sends elsewhere.
- `name` (String) The pipeline's name, with at least one letter or digit, unique in the cluster ignoring case.

### Optional

- `field_routing` (Attributes) Sends each event to the table a field in it names. (see [below for nested schema](#nestedatt--field_routing))
- `query` (String) KQL run on each event before it is routed. Unset, events are stored as they were decoded.
- `redact_secrets` (Boolean) Masks every secret found with high confidence in an event before anything else sees the event. Defaults to `false`.
- `report_secrets` (Boolean) Counts every secret in an event and leaves the event as it came. Defaults to `false`.
- `routes` (Map of String) A table id for each signal that goes somewhere other than the default table. The keys are `logs`, `traces` and `metrics`.

### Read-Only

- `id` (String) The pipeline's id.
- `managed_by` (String) The manager Berserk records for the ingest pipeline: the provider's `managed_by`. When Berserk records another manager or none, as after an import or `bzrk ingest-pipeline release`, the plan records it again.
- `revision` (Number) Bumped by every change to the pipeline. An update is refused when the pipeline changed since it was read.

<a id="nestedatt--field_routing"></a>
### Nested Schema for `field_routing`

Required:

- `default_database_id` (String) The id of the database a `table` without a database is looked up in.
- `field` (String) The KQL path of the field. Its value is `table` or `database.table`.

## Import

Import a pipeline by its name or id:

```terraform
import {
  to = berserk_ingest_pipeline.app
  id = "app"
}
```

The first `apply` after the import records the provider's `managed_by` as the pipeline's manager.
