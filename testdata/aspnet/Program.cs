using Microsoft.AspNetCore.Mvc;
using OrdersApi.Models;

var builder = WebApplication.CreateBuilder(args);
var app = builder.Build();

app.MapGet("/health", () => Results.Ok(new { ok = true }))
   .WithName("GetHealth")
   .WithSummary("Health check")
   .WithTags("health");

var customers = app.MapGroup("/api/v1/customers")
    .RequireAuthorization()
    .WithTags("customers");

customers.MapGet("/", ([FromQuery] int limit = 20) => Results.Ok())
    .WithName("ListCustomers")
    .WithSummary("List customers");

customers.MapPost("/", ([FromBody] CreateCustomerRequest req, CancellationToken ct) => Results.Created("/api/v1/customers/1", req))
    .WithName("CreateCustomer")
    .WithSummary("Create a customer");

app.MapControllers();
app.Run();
