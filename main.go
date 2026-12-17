package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/berserkdb/terraform-provider-berserk/internal/provider"
)

// Set by the release build.
var version = "dev"

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "start the provider for a debugger: Terraform or OpenTofu attaches through TF_REATTACH_PROVIDERS")
	flag.Parse()

	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.terraform.io/berserkdb/berserk",
		Debug:   debug,
	})
	if err != nil {
		log.Fatal(err)
	}
}
