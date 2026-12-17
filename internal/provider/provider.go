package provider

import (
	"context"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	endpointEnv    = "BZRK_ENDPOINT"
	tokenEnv       = "BZRK_BEARER_TOKEN"
	defaultManager = "terraform"
)

var _ provider.Provider = &berserkProvider{}

type berserkProvider struct {
	version string
}

type providerModel struct {
	Endpoint  types.String `tfsdk:"endpoint"`
	Token     types.String `tfsdk:"token"`
	ManagedBy types.String `tfsdk:"managed_by"`
}

func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &berserkProvider{version: version}
	}
}

func (p *berserkProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "berserk"
	resp.Version = p.version
}

func (p *berserkProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the databases, tables, ingest pipelines and ingest tokens of a Berserk cluster through its gateway.",
		Attributes: map[string]schema.Attribute{
			"endpoint": schema.StringAttribute{
				MarkdownDescription: "The gateway's URL, the one the `bzrk` CLI uses, such as `https://berserk.example.com`. A path after the host, such as a tenant's, is kept. An `http://` URL sends the token unencrypted: use one only inside the cluster's network. Defaults to the `" + endpointEnv + "` environment variable.",
				Optional:            true,
			},
			"token": schema.StringAttribute{
				MarkdownDescription: "A service account token (`bz_sp_…`). Defaults to the `" + tokenEnv + "` environment variable.",
				Optional:            true,
				Sensitive:           true,
			},
			"managed_by": schema.StringAttribute{
				MarkdownDescription: "The manager Berserk records for each object this configuration creates or imports. Berserk's UI and the `bzrk` CLI show it beside the object. Name the configuration, such as `terraform:github.com/acme/infra`: 1 to 256 bytes without control characters. Defaults to `" + defaultManager + "`.",
				Optional:            true,
				Validators:          managerValidators(),
			},
		},
	}
}

func (p *berserkProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if config.Endpoint.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("endpoint"), "Unknown endpoint",
			"The endpoint depends on a value that is known only after apply. Set it to a value known at plan time.")
	}
	if config.Token.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("token"), "Unknown token",
			"The token depends on a value that is known only after apply. Set it to a value known at plan time.")
	}
	if config.ManagedBy.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("managed_by"), "Unknown manager",
			"The manager depends on a value that is known only after apply. Set it to a value known at plan time.")
	}
	if resp.Diagnostics.HasError() {
		return
	}

	endpoint := os.Getenv(endpointEnv)
	if !config.Endpoint.IsNull() {
		endpoint = config.Endpoint.ValueString()
	}
	token := os.Getenv(tokenEnv)
	if !config.Token.IsNull() {
		token = config.Token.ValueString()
	}
	if endpoint == "" {
		resp.Diagnostics.AddAttributeError(path.Root("endpoint"), "Missing endpoint",
			"Set endpoint in the provider block, or the "+endpointEnv+" environment variable, to the gateway's URL.")
	}
	if token == "" {
		resp.Diagnostics.AddAttributeError(path.Root("token"), "Missing token",
			"Set token in the provider block, or the "+tokenEnv+" environment variable, to a service account token.")
	}
	if resp.Diagnostics.HasError() {
		return
	}

	manager := defaultManager
	if !config.ManagedBy.IsNull() {
		manager = config.ManagedBy.ValueString()
	}
	c, err := newClient(endpoint, token, manager, p.version)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("endpoint"), "Invalid endpoint", err.Error())
		return
	}
	resp.DataSourceData = c
	resp.ResourceData = c
}

func (p *berserkProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		newDatabaseResource,
		newTableResource,
		newIngestPipelineResource,
		newIngestTokenResource,
	}
}

func (p *berserkProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		newDatabaseDataSource,
		newTableDataSource,
	}
}
