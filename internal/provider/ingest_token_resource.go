package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/berserkdb/terraform-provider-berserk/internal/metapb"
)

var (
	_ resource.Resource                = &ingestTokenResource{}
	_ resource.ResourceWithConfigure   = &ingestTokenResource{}
	_ resource.ResourceWithImportState = &ingestTokenResource{}
	_ resource.ResourceWithModifyPlan  = &ingestTokenResource{}
)

type ingestTokenResource struct {
	client *client
}

type ingestTokenModel struct {
	ID         types.String `tfsdk:"id"`
	Name       types.String `tfsdk:"name"`
	PipelineID types.String `tfsdk:"pipeline_id"`
	Token      types.String `tfsdk:"token"`
	TokenHint  types.String `tfsdk:"token_hint"`
	CreatedAt  types.String `tfsdk:"created_at"`
	ManagedBy  types.String `tfsdk:"managed_by"`
}

func newIngestTokenResource() resource.Resource {
	return &ingestTokenResource{}
}

func (r *ingestTokenResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ingest_token"
}

func (r *ingestTokenResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An ingest token: senders present it with the data they send. Its ingest pipeline decides which table each event goes to.\n\n" +
			"Berserk returns the token only when it is created. It is kept in the state, so protect the state like the token itself.\n\n" +
			"Destroying a token deletes it with a restore window, and the name stays taken until Berserk purges the token, at least 7 days later. " +
			"A plan that creates a token of a taken name fails, so a token cannot be replaced under its own name, such as with `-replace`: " +
			"to rotate a token, change its name.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The token's id.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The token's name, with at least one letter or digit, unique in the cluster ignoring case. Changing the case of A to Z keeps the token. A token cannot be renamed, so any other change replaces it, and with it the token value; a change in the case of other letters is refused. A new name must be known when planning.",
				Required:            true,
				Validators:          nameValidators(),
				PlanModifiers:       []planmodifier.String{replaceUnlessCaseOnly("ingest token")},
			},
			"pipeline_id": schema.StringAttribute{
				MarkdownDescription: "The id of the ingest pipeline that routes the data sent with the token. Changing it keeps the token value.",
				Required:            true,
			},
			"token": schema.StringAttribute{
				MarkdownDescription: "The token value senders present. Empty after an import: Berserk returns it only when the token is created.",
				Computed:            true,
				Sensitive:           true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"token_hint": schema.StringAttribute{
				MarkdownDescription: "The last four characters of the token value.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "When the token was created.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"managed_by": managerAttribute("ingest token"),
		},
	}
}

func (r *ingestTokenResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *ingestTokenResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	planManager(ctx, r.client, "ingest token", req, resp)
	if name, ok := plannedCreateName(ctx, r.client, req, &resp.Diagnostics); ok {
		refuseTakenName(&resp.Diagnostics, "ingest token", name, func() ([]*metapb.IngestTokenInfo, error) {
			return r.client.listTokens(ctx, true)
		})
	}
}

func (r *ingestTokenResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ingestTokenModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := plan.Name.ValueString()
	plan.ManagedBy = types.StringValue(r.client.manager)
	created, err := r.client.tokens.CreateIngestToken(ctx, &metapb.CreateIngestTokenRequest{
		Name:      name,
		Pipeline:  &metapb.CreateIngestTokenRequest_PipelineId{PipelineId: plan.PipelineID.ValueString()},
		ManagedBy: optionalString(plan.ManagedBy),
	})
	if err != nil {
		hint := nameTakenHint(err, "ingest token", name, func() ([]*metapb.IngestTokenInfo, error) {
			return r.client.listTokens(ctx, true)
		})
		resp.Diagnostics.AddError(fmt.Sprintf("Creating ingest token %q failed", name), describeRPCError(err)+hint)
		return
	}
	info := created.GetToken()
	plan.ID = types.StringValue(info.GetId())
	plan.Token = types.StringValue(created.GetPlaintextToken())
	plan.TokenHint = types.StringValue(info.GetTokenHint())
	plan.CreatedAt = types.StringValue(info.GetCreatedAt())
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ingestTokenResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ingestTokenModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := r.client.tokens.GetIngestToken(ctx, &metapb.GetIngestTokenRequest{TokenId: state.ID.ValueString()})
	if isNotFound(err) || (err == nil && got.GetToken().GetTombstone() != nil) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addRPCError(&resp.Diagnostics, "Reading ingest token failed", err)
		return
	}
	info := got.GetToken()
	state.Name = keepName(state.Name, info.GetName())
	state.PipelineID = types.StringValue(info.GetPipelineId())
	state.TokenHint = types.StringValue(info.GetTokenHint())
	state.CreatedAt = types.StringValue(info.GetCreatedAt())
	state.ManagedBy = stringOrNull(info.ManagedBy)
	if state.Token.IsUnknown() {
		state.Token = types.StringNull()
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *ingestTokenResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state ingestTokenModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.PipelineID.Equal(state.PipelineID) {
		_, err := r.client.tokens.SetIngestTokenPipeline(ctx, &metapb.SetIngestTokenPipelineRequest{
			TokenId:  state.ID.ValueString(),
			Pipeline: &metapb.SetIngestTokenPipelineRequest_PipelineId{PipelineId: plan.PipelineID.ValueString()},
		})
		if err != nil {
			addRPCError(&resp.Diagnostics, fmt.Sprintf("Moving ingest token %q to another pipeline failed", state.Name.ValueString()), err)
			return
		}
	}
	plan.ManagedBy = types.StringValue(r.client.manager)
	if !plan.ManagedBy.Equal(state.ManagedBy) {
		_, err := r.client.tokens.SetIngestTokenManager(ctx, &metapb.SetIngestTokenManagerRequest{
			TokenId:   state.ID.ValueString(),
			ManagedBy: optionalString(plan.ManagedBy),
		})
		if err != nil {
			addRPCError(&resp.Diagnostics, fmt.Sprintf("Recording the manager of ingest token %q failed", state.Name.ValueString()), err)
			return
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ingestTokenResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ingestTokenModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.client.tokens.DeleteIngestToken(ctx, &metapb.DeleteIngestTokenRequest{TokenId: state.ID.ValueString()})
	if err != nil && !isNotFound(err) {
		addRPCError(&resp.Diagnostics, fmt.Sprintf("Deleting ingest token %q failed", state.Name.ValueString()), err)
	}
}

func (r *ingestTokenResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	items, err := r.client.listTokens(ctx, false)
	if err != nil {
		addRPCError(&resp.Diagnostics, "Listing ingest tokens failed", err)
		return
	}
	token, ok := findByIDOrName(items, req.ID)
	if !ok {
		resp.Diagnostics.AddError("Ingest token not found", fmt.Sprintf("No ingest token has the name or id %q.", req.ID))
		return
	}
	if token.GetSystem() {
		refuseSystemImport(&resp.Diagnostics, "ingest token", token.GetName(), "")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), token.GetId())...)
}
