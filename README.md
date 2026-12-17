# Berserk provider for Terraform and OpenTofu

Manages the databases, tables, ingest pipelines and ingest tokens of a [Berserk](https://berserk.dev) cluster.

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
  # The token comes from BZRK_BEARER_TOKEN.
}

resource "berserk_database" "app" {
  name = "app"
}

resource "berserk_table" "logs" {
  database_id = berserk_database.app.id
  name        = "logs"
  retention   = "30d"
}
```

The documentation, with authentication and every resource, is on the
[Terraform Registry](https://registry.terraform.io/providers/berserkdb/berserk/latest/docs)
and the [OpenTofu Registry](https://search.opentofu.org/provider/berserkdb/berserk/latest),
and in [`docs/`](docs/index.md).

## Building

```shell
go build -o terraform-provider-berserk .
```

## Source

This repository is a copy of the provider's source, published with each release.
Changes made here are replaced by the next release.

## License

Apache License 2.0, in [LICENSE](LICENSE).
