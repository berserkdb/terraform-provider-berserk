package provider

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ datasource.DataSourceWithConfigure = &databaseDataSource{}
	_ datasource.DataSourceWithConfigure = &tableDataSource{}
)

type databaseDataSource struct {
	client *client
}

type databaseDataModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
}

func newDatabaseDataSource() datasource.DataSource {
	return &databaseDataSource{}
}

func (d *databaseDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database"
}

func (d *databaseDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Looks up a database by name, such as one Berserk created or one managed elsewhere.",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				MarkdownDescription: "The database's name, compared ignoring the case of A to Z.",
				Required:            true,
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "The database's id.",
				Computed:            true,
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "The database's description.",
				Computed:            true,
			},
		},
	}
}

func (d *databaseDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *databaseDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config databaseDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	items, err := d.client.listDatabases(ctx, false)
	if err != nil {
		addRPCError(&resp.Diagnostics, "Listing databases failed", err)
		return
	}
	db, ok := findByName(items, config.Name.ValueString())
	if !ok {
		resp.Diagnostics.AddError("Database not found", fmt.Sprintf("No database is named %q.", config.Name.ValueString()))
		return
	}
	config.ID = types.StringValue(db.GetId())
	config.Name = keepName(config.Name, db.GetName())
	config.Description = stringOrNull(db.Description)
	resp.Diagnostics.Append(resp.State.Set(ctx, &config)...)
}

type tableDataSource struct {
	client *client
}

type tableDataModel struct {
	ID          types.String `tfsdk:"id"`
	DatabaseID  types.String `tfsdk:"database_id"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
	Retention   types.String `tfsdk:"retention"`
}

func newTableDataSource() datasource.DataSource {
	return &tableDataSource{}
}

func (d *tableDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_table"
}

func (d *tableDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Looks up a table by name in a database.",
		Attributes: map[string]schema.Attribute{
			"database_id": schema.StringAttribute{
				MarkdownDescription: "The id of the table's database.",
				Required:            true,
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The table's name, compared ignoring the case of A to Z.",
				Required:            true,
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "The table's id.",
				Computed:            true,
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "The table's description.",
				Computed:            true,
			},
			"retention": schema.StringAttribute{
				MarkdownDescription: "How long the table keeps its data, in days, hours, minutes and seconds, such as `30d` or `7d 12h`. Null when no retention is configured.",
				Computed:            true,
			},
		},
	}
}

func (d *tableDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *tableDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config tableDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := config.Name.ValueString()
	items, err := d.client.listTables(ctx, config.DatabaseID.ValueString(), false)
	if err != nil {
		addRPCError(&resp.Diagnostics, "Listing tables failed", err)
		return
	}
	table, ok := findByName(items, name)
	if !ok {
		resp.Diagnostics.AddError("Table not found", fmt.Sprintf("No table in database %q is named %q.", config.DatabaseID.ValueString(), name))
		return
	}
	config.ID = types.StringValue(table.GetId())
	config.Name = keepName(config.Name, table.GetName())
	config.Description = stringOrNull(table.Description)
	config.Retention = types.StringNull()
	if ns := table.RetentionNs; ns != nil {
		config.Retention = types.StringValue(formatRetention(time.Duration(*ns)))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &config)...)
}
