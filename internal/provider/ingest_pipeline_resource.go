package provider

import (
	"context"
	"fmt"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/berserkdb/terraform-provider-berserk/internal/metapb"
)

var (
	_ resource.Resource                = &ingestPipelineResource{}
	_ resource.ResourceWithConfigure   = &ingestPipelineResource{}
	_ resource.ResourceWithImportState = &ingestPipelineResource{}
	_ resource.ResourceWithModifyPlan  = &ingestPipelineResource{}
)

var signals = map[string]metapb.IngestSignal{
	"logs":    metapb.IngestSignal_INGEST_SIGNAL_LOGS,
	"traces":  metapb.IngestSignal_INGEST_SIGNAL_TRACES,
	"metrics": metapb.IngestSignal_INGEST_SIGNAL_METRICS,
}

type ingestPipelineResource struct {
	client *client
}

type ingestPipelineModel struct {
	ID             types.String       `tfsdk:"id"`
	Name           types.String       `tfsdk:"name"`
	DefaultTableID types.String       `tfsdk:"default_table_id"`
	Routes         types.Map          `tfsdk:"routes"`
	FieldRouting   *fieldRoutingModel `tfsdk:"field_routing"`
	Query          types.String       `tfsdk:"query"`
	RedactSecrets  types.Bool         `tfsdk:"redact_secrets"`
	ReportSecrets  types.Bool         `tfsdk:"report_secrets"`
	Revision       types.Int64        `tfsdk:"revision"`
	ManagedBy      types.String       `tfsdk:"managed_by"`
}

type fieldRoutingModel struct {
	Field             types.String `tfsdk:"field"`
	DefaultDatabaseID types.String `tfsdk:"default_database_id"`
}

func newIngestPipelineResource() resource.Resource {
	return &ingestPipelineResource{}
}

func (r *ingestPipelineResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ingest_pipeline"
}

func (r *ingestPipelineResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An ingest pipeline: it decides which table each event sent with its ingest tokens goes to. " +
			"An event goes to the table its signal is routed to, else to the default table. " +
			"With field routing, an event goes to the table a field in it names.\n\n" +
			"Destroying a pipeline deletes it with a restore window, and one that an ingest token still points at is refused. " +
			"The name stays taken until Berserk purges the pipeline, at least 7 days later: " +
			"a plan that creates a pipeline of the same name fails, including one that replaces the pipeline under its own name, such as with `-replace`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The pipeline's id.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The pipeline's name, with at least one letter or digit, unique in the cluster ignoring case.",
				Required:            true,
				Validators:          nameValidators(),
			},
			"default_table_id": schema.StringAttribute{
				MarkdownDescription: "The id of the table that gets every event no route or field sends elsewhere.",
				Required:            true,
			},
			"routes": schema.MapAttribute{
				MarkdownDescription: "A table id for each signal that goes somewhere other than the default table. The keys are `logs`, `traces` and `metrics`.",
				ElementType:         types.StringType,
				Optional:            true,
				Validators: []validator.Map{
					mapvalidator.SizeAtLeast(1),
					mapvalidator.KeysAre(stringvalidator.OneOf("logs", "traces", "metrics")),
				},
			},
			"field_routing": schema.SingleNestedAttribute{
				MarkdownDescription: "Sends each event to the table a field in it names.",
				Optional:            true,
				Attributes: map[string]schema.Attribute{
					"field": schema.StringAttribute{
						MarkdownDescription: "The KQL path of the field. Its value is `table` or `database.table`.",
						Required:            true,
						Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
					},
					"default_database_id": schema.StringAttribute{
						MarkdownDescription: "The id of the database a `table` without a database is looked up in.",
						Required:            true,
					},
				},
			},
			"query": schema.StringAttribute{
				MarkdownDescription: "KQL run on each event before it is routed. Unset, events are stored as they were decoded.",
				Optional:            true,
				Validators:          []validator.String{notBlankValidator{}},
			},
			"redact_secrets": schema.BoolAttribute{
				MarkdownDescription: "Masks every secret found with high confidence in an event before anything else sees the event. Defaults to `false`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"report_secrets": schema.BoolAttribute{
				MarkdownDescription: "Counts every secret in an event and leaves the event as it came. Defaults to `false`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"revision": schema.Int64Attribute{
				MarkdownDescription: "Bumped by every change to the pipeline. An update is refused when the pipeline changed since it was read.",
				Computed:            true,
			},
			"managed_by": managerAttribute("ingest pipeline"),
		},
	}
}

func (r *ingestPipelineResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *ingestPipelineResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	planManager(ctx, r.client, "ingest pipeline", req, resp)
	if name, ok := plannedCreateName(ctx, r.client, req, &resp.Diagnostics); ok {
		refuseTakenName(&resp.Diagnostics, "ingest pipeline", name, func() ([]*metapb.IngestPipelineInfo, error) {
			return r.client.listPipelines(ctx, true)
		})
	}
}

func (r *ingestPipelineResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ingestPipelineModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	routes, diags := routesOf(ctx, plan.Routes)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ManagedBy = types.StringValue(r.client.manager)
	request := &metapb.CreateIngestPipelineRequest{
		Name:          plan.Name.ValueString(),
		DefaultTable:  tableChoice(plan.DefaultTableID.ValueString()),
		Query:         optionalString(plan.Query),
		RedactSecrets: plan.RedactSecrets.ValueBool(),
		ReportSecrets: plan.ReportSecrets.ValueBool(),
		ManagedBy:     optionalString(plan.ManagedBy),
	}
	for _, route := range routes {
		request.Routes = append(request.Routes, &metapb.IngestRouteChoice{Signal: route.GetSignal(), Table: tableChoice(route.GetTableId())})
	}
	if plan.FieldRouting != nil {
		request.FieldRouting = &metapb.FieldRoutingChoice{
			Field: plan.FieldRouting.Field.ValueString(),
			DefaultDatabase: &metapb.IngestDatabaseChoice{
				Database: &metapb.IngestDatabaseChoice_DatabaseId{DatabaseId: plan.FieldRouting.DefaultDatabaseID.ValueString()},
			},
		}
	}
	name := plan.Name.ValueString()
	created, err := r.client.pipelines.CreateIngestPipeline(ctx, request)
	if err != nil {
		hint := nameTakenHint(err, "ingest pipeline", name, func() ([]*metapb.IngestPipelineInfo, error) {
			return r.client.listPipelines(ctx, true)
		})
		resp.Diagnostics.AddError(fmt.Sprintf("Creating ingest pipeline %q failed", name), describeRPCError(err)+hint)
		return
	}
	plan.ID = types.StringValue(created.GetPipeline().GetId())
	plan.Revision = types.Int64Value(int64(created.GetPipeline().GetRevision()))
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ingestPipelineResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ingestPipelineModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := r.client.pipelines.GetIngestPipeline(ctx, &metapb.GetIngestPipelineRequest{PipelineId: state.ID.ValueString()})
	if isNotFound(err) || (err == nil && got.GetPipeline().GetTombstone() != nil) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addRPCError(&resp.Diagnostics, "Reading ingest pipeline failed", err)
		return
	}
	pipeline := got.GetPipeline()
	state.Name = keepName(state.Name, pipeline.GetName())
	state.DefaultTableID = types.StringValue(pipeline.GetDefaultTableId())
	routes, diags := routesValue(pipeline.GetRoutes())
	resp.Diagnostics.Append(diags...)
	state.Routes = routes
	state.FieldRouting = nil
	if fr := pipeline.GetFieldRouting(); fr != nil {
		state.FieldRouting = &fieldRoutingModel{
			Field:             types.StringValue(fr.GetField()),
			DefaultDatabaseID: types.StringValue(fr.GetDefaultDatabaseId()),
		}
	}
	state.Query = stringOrNull(pipeline.Query)
	state.RedactSecrets = types.BoolValue(pipeline.GetRedactSecrets())
	state.ReportSecrets = types.BoolValue(pipeline.GetReportSecrets())
	state.Revision = types.Int64Value(int64(pipeline.GetRevision()))
	state.ManagedBy = stringOrNull(pipeline.ManagedBy)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *ingestPipelineResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state ingestPipelineModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := state.Name.ValueString()
	revision := state.Revision
	// The plan knows the revision only when nothing but the manager changed,
	// and an update would bump it.
	if plan.Revision.IsUnknown() {
		updated, diags := r.updateSettings(ctx, plan, state)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		revision = types.Int64Value(int64(updated.GetRevision()))
	}
	plan.ManagedBy = types.StringValue(r.client.manager)
	if !plan.ManagedBy.Equal(state.ManagedBy) {
		set, err := r.client.pipelines.SetIngestPipelineManager(ctx, &metapb.SetIngestPipelineManagerRequest{
			PipelineId: state.ID.ValueString(),
			ManagedBy:  optionalString(plan.ManagedBy),
		})
		if err != nil {
			addRPCError(&resp.Diagnostics, fmt.Sprintf("Recording the manager of ingest pipeline %q failed", name), err)
			return
		}
		// Recording a manager keeps the revision, so another one is a change made
		// in Berserk since the plan. The state keeps the revision of the settings
		// it holds, so an update without a refresh is refused, not lost.
		if current := int64(set.GetPipeline().GetRevision()); current != revision.ValueInt64() {
			resp.Diagnostics.AddWarning(fmt.Sprintf("Ingest pipeline %q changed in Berserk", name),
				fmt.Sprintf("Ingest pipeline %q is at revision %d in Berserk, not %d: it was changed since the plan. Run plan again to see the change.",
					name, current, revision.ValueInt64()))
		}
	}
	plan.ID = state.ID
	plan.Revision = revision
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ingestPipelineResource) updateSettings(ctx context.Context, plan, state ingestPipelineModel) (*metapb.IngestPipelineInfo, diag.Diagnostics) {
	routes, diags := routesOf(ctx, plan.Routes)
	if diags.HasError() {
		return nil, diags
	}
	redact, report := plan.RedactSecrets.ValueBool(), plan.ReportSecrets.ValueBool()
	request := &metapb.UpdateIngestPipelineRequest{
		PipelineId:       state.ID.ValueString(),
		ExpectedRevision: uint64(state.Revision.ValueInt64()),
		Name:             plan.Name.ValueString(),
		DefaultTableId:   plan.DefaultTableID.ValueString(),
		Routes:           routes,
		Query:            optionalString(plan.Query),
		RedactSecrets:    &redact,
		ReportSecrets:    &report,
	}
	if plan.FieldRouting != nil {
		request.FieldRouting = &metapb.FieldRouting{
			Field:             plan.FieldRouting.Field.ValueString(),
			DefaultDatabaseId: plan.FieldRouting.DefaultDatabaseID.ValueString(),
		}
	}
	updated, err := r.client.pipelines.UpdateIngestPipeline(ctx, request)
	if err != nil {
		diags.AddError(fmt.Sprintf("Updating ingest pipeline %q failed", state.Name.ValueString()), describeRPCError(err))
		return nil, diags
	}
	return updated.GetPipeline(), diags
}

func (r *ingestPipelineResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ingestPipelineModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.client.pipelines.DeleteIngestPipeline(ctx, &metapb.DeleteIngestPipelineRequest{PipelineId: state.ID.ValueString()})
	if err != nil && !isNotFound(err) {
		addRPCError(&resp.Diagnostics, fmt.Sprintf("Deleting ingest pipeline %q failed", state.Name.ValueString()), err)
	}
}

func (r *ingestPipelineResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	items, err := r.client.listPipelines(ctx, false)
	if err != nil {
		addRPCError(&resp.Diagnostics, "Listing ingest pipelines failed", err)
		return
	}
	pipeline, ok := findByIDOrName(items, req.ID)
	if !ok {
		resp.Diagnostics.AddError("Ingest pipeline not found", fmt.Sprintf("No ingest pipeline has the name or id %q.", req.ID))
		return
	}
	if pipeline.GetSystem() {
		refuseSystemImport(&resp.Diagnostics, "ingest pipeline", pipeline.GetName(), "")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), pipeline.GetId())...)
}

func tableChoice(tableID string) *metapb.IngestTableChoice {
	return &metapb.IngestTableChoice{Table: &metapb.IngestTableChoice_TableId{TableId: tableID}}
}

func routesOf(ctx context.Context, m types.Map) ([]*metapb.IngestPipelineRoute, diag.Diagnostics) {
	if m.IsNull() {
		return nil, nil
	}
	var tables map[string]string
	diags := m.ElementsAs(ctx, &tables, false)
	if diags.HasError() {
		return nil, diags
	}
	names := make([]string, 0, len(tables))
	for name := range tables {
		names = append(names, name)
	}
	sort.Strings(names)
	routes := make([]*metapb.IngestPipelineRoute, 0, len(names))
	for _, name := range names {
		signal, ok := signals[name]
		if !ok {
			diags.AddAttributeError(path.Root("routes"), "Unknown signal", fmt.Sprintf("%q is not a signal: use logs, traces or metrics.", name))
			continue
		}
		routes = append(routes, &metapb.IngestPipelineRoute{Signal: signal, TableId: tables[name]})
	}
	return routes, diags
}

func routesValue(routes []*metapb.IngestPipelineRoute) (types.Map, diag.Diagnostics) {
	var diags diag.Diagnostics
	if len(routes) == 0 {
		return types.MapNull(types.StringType), diags
	}
	elements := make(map[string]attr.Value, len(routes))
	for _, route := range routes {
		name := ""
		for n, s := range signals {
			if s == route.GetSignal() {
				name = n
			}
		}
		if name == "" {
			diags.AddError("Unknown signal", fmt.Sprintf("The pipeline routes signal %s, which this provider does not know. Upgrade the provider.", route.GetSignal()))
			continue
		}
		elements[name] = types.StringValue(route.GetTableId())
	}
	m, d := types.MapValue(types.StringType, elements)
	diags.Append(d...)
	return m, diags
}
