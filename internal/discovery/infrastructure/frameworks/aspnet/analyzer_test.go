package aspnet

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func TestDetectProject_WebVsConsole(t *testing.T) {
	t.Run("web sdk detected", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, dir, "OrdersApi.csproj", `<Project Sdk="Microsoft.NET.Sdk.Web"><PropertyGroup><TargetFramework>net8.0</TargetFramework></PropertyGroup></Project>`)
		ok, err := NewAnalyzer().Detect(context.Background(), dir)
		if err != nil || !ok {
			t.Fatalf("expected Detect=true, got ok=%v err=%v", ok, err)
		}
	})

	t.Run("plain console app not detected", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, dir, "ConsoleApp.csproj", `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><OutputType>Exe</OutputType></PropertyGroup></Project>`)
		writeTestFile(t, dir, "Program.cs", `Console.WriteLine("hello");`)
		ok, err := NewAnalyzer().Detect(context.Background(), dir)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if ok {
			t.Fatalf("expected Detect=false for plain console app")
		}
	})
}

func TestAnalyze_ControllersAndMinimalAPIs(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "BillingApi.csproj", `
<Project Sdk="Microsoft.NET.Sdk.Web">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <AssemblyName>BillingService</AssemblyName>
    <Version>2.4.0</Version>
    <Description>Billing and invoices API</Description>
  </PropertyGroup>
</Project>`)
	writeTestFile(t, dir, "Properties/launchSettings.json", `{
  "profiles": {
    "http": {
      "applicationUrl": "http://localhost:5234;https://localhost:7234"
    }
  }
}`)
	writeTestFile(t, dir, "Models/InvoiceDtos.cs", `
using System.ComponentModel.DataAnnotations;
using System.Text.Json.Serialization;

namespace BillingService.Models;

public enum InvoiceStatus { Draft, Issued, Paid }

public record InvoiceLineDto(
	[property: Required] string Sku,
	[property: Range(1, 1000)] int Quantity
);

public class CreateInvoiceRequest
{
	/// <summary>Customer email address.</summary>
	[Required, EmailAddress]
	[JsonPropertyName("customer_email")]
	public string CustomerEmail { get; set; } = string.Empty;

	public InvoiceStatus Status { get; set; }

	public List<InvoiceLineDto> Lines { get; set; } = new();

	public string? Notes { get; set; }

	[JsonIgnore]
	public string InternalSecret { get; set; } = "";
}
`)
	writeTestFile(t, dir, "Controllers/InvoicesController.cs", `
using Microsoft.AspNetCore.Authorization;
using Microsoft.AspNetCore.Mvc;
using BillingService.Models;

namespace BillingService.Controllers;

[ApiController]
[Route("api/v1/[controller]")]
[Authorize]
public class InvoicesController : ControllerBase
{
	/// <summary>List invoices with optional status filter.</summary>
	[HttpGet]
	[AllowAnonymous]
	public IActionResult ListInvoices([FromQuery] InvoiceStatus? status, [FromQuery(Name = "page_size")] int pageSize = 20)
		=> Ok();

	[HttpGet("{id:guid}")]
	public IActionResult GetInvoice(Guid id, [FromHeader(Name = "X-Tenant-Id")] string tenantId, CancellationToken ct)
		=> Ok();

	[HttpPost]
	public IActionResult CreateInvoice([FromBody] CreateInvoiceRequest req, CancellationToken ct)
		=> Created("", req);
}
`)
	writeTestFile(t, dir, "Program.cs", `
var builder = WebApplication.CreateBuilder(args);
var app = builder.Build();

app.MapGet("/health", () => new { ok = true })
   .WithName("GetHealth")
   .WithTags("health");

var customers = app.MapGroup("/api/v1/customers")
	.RequireAuthorization()
	.WithTags("customers");

customers.MapGet("/{id:int}", (int id, [FromQuery] bool includeOrders = false) => new { id })
	.WithSummary("Get customer by ID");

app.Run();
`)

	fixedNow := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	ir, err := NewAnalyzer(WithClock(func() time.Time { return fixedNow })).Analyze(context.Background(), dir)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}

	if ir.Source.SpecFormat != shared.SpecCSharpAST || ir.Source.Framework != "aspnet" {
		t.Fatalf("unexpected source: %+v", ir.Source)
	}
	if ir.API.Name != "billing-service" || ir.API.Version != "2.4.0" || ir.API.BaseURL != "http://localhost:5234" {
		t.Fatalf("unexpected API info: %+v", ir.API)
	}
	if len(ir.Auth) != 1 || ir.Auth[0].Type != shared.AuthBearer {
		t.Fatalf("expected bearerAuth scheme, got %+v", ir.Auth)
	}
	if len(ir.Tools) != 5 {
		t.Fatalf("expected 5 tools, got %d", len(ir.Tools))
	}

	byPath := map[string]shared.ToolSpec{}
	for _, tl := range ir.Tools {
		byPath[string(tl.HTTP.Method)+" "+tl.HTTP.Path] = tl
	}

	// ListInvoices: AllowAnonymous overrides class Authorize
	listTool := byPath["GET /api/v1/invoices"]
	if len(listTool.AuthIDs) != 0 {
		t.Fatalf("expected AllowAnonymous to clear auth on ListInvoices, got %v", listTool.AuthIDs)
	}
	if listTool.DescriptionSource != shared.DescriptionJSDoc || listTool.Description != "List invoices with optional status filter." {
		t.Fatalf("unexpected XML doc description: %q (%s)", listTool.Description, listTool.DescriptionSource)
	}
	if _, ok := listTool.InputSchema.Properties["page_size"]; !ok {
		t.Fatalf("expected page_size query param from [FromQuery(Name = \"page_size\")], got %+v", listTool.InputSchema.Properties)
	}

	// GetInvoice: path guid + X-Tenant-Id header + CancellationToken skipped + bearerAuth
	getTool := byPath["GET /api/v1/invoices/{id}"]
	if len(getTool.AuthIDs) != 1 {
		t.Fatalf("expected bearerAuth on GetInvoice, got %v", getTool.AuthIDs)
	}
	if idProp := getTool.InputSchema.Properties["id"]; idProp == nil || idProp.Format != "uuid" {
		t.Fatalf("expected uuid format for Guid id, got %+v", idProp)
	}
	if _, ok := getTool.InputSchema.Properties["ct"]; ok {
		t.Fatalf("CancellationToken should be skipped")
	}
	if _, ok := getTool.InputSchema.Properties["x_tenant_id"]; !ok {
		t.Fatalf("expected x_tenant_id header param, got %+v", getTool.InputSchema.Properties)
	}

	// CreateInvoice: DTO schema with JsonPropertyName, DataAnnotations, Enum, nested record, JsonIgnore excluded
	createTool := byPath["POST /api/v1/invoices"]
	body := createTool.InputSchema.Properties["body"]
	if body == nil || body.Type != shared.TypeObject {
		t.Fatalf("expected object body schema, got %+v", body)
	}
	if emailProp := body.Properties["customer_email"]; emailProp == nil || emailProp.Format != "email" {
		t.Fatalf("expected customer_email with format=email, got %+v", emailProp)
	}
	if _, hasIgnored := body.Properties["internalSecret"]; hasIgnored {
		t.Fatalf("expected [JsonIgnore] field to be excluded")
	}
	if statusProp := body.Properties["status"]; statusProp == nil || len(statusProp.Enum) != 3 {
		t.Fatalf("expected 3 enum values for InvoiceStatus, got %+v", statusProp)
	}

	// Minimal API MapGroup + WithTags + RequireAuthorization
	custTool := byPath["GET /api/v1/customers/{id}"]
	if custTool.Group != "customers" || len(custTool.AuthIDs) != 1 {
		t.Fatalf("expected customers group + bearerAuth, got group=%q auth=%v", custTool.Group, custTool.AuthIDs)
	}
	if idProp := custTool.InputSchema.Properties["id"]; idProp == nil || idProp.Type != shared.TypeInteger {
		t.Fatalf("expected integer id on minimal API, got %+v", idProp)
	}
}

func writeTestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
