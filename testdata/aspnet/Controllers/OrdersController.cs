using Microsoft.AspNetCore.Authorization;
using Microsoft.AspNetCore.Mvc;
using OrdersApi.Models;

namespace OrdersApi.Controllers;

[ApiController]
[Route("api/v1/[controller]")]
[Authorize]
public class OrdersController : ControllerBase
{
    /// <summary>List orders filtered by status.</summary>
    [HttpGet]
    public IActionResult ListOrders([FromQuery] OrderStatus? status, [FromQuery] int page = 1)
        => Ok();

    /// <summary>Get order details by GUID.</summary>
    [HttpGet("{id:guid}")]
    public IActionResult GetOrder(Guid id, [FromHeader(Name = "X-Tenant-Id")] string tenantId, CancellationToken ct)
        => Ok();

    /// <summary>Create a new order.</summary>
    [HttpPost]
    public IActionResult CreateOrder([FromBody] CreateOrderRequest request, CancellationToken ct)
        => Created("", request);

    /// <summary>Update an existing order.</summary>
    [HttpPut("{id:guid}")]
    public IActionResult UpdateOrder(Guid id, [FromBody] CreateOrderRequest request)
        => Ok(request);

    /// <summary>Delete an order.</summary>
    [HttpDelete("{id:guid}")]
    public IActionResult DeleteOrder(Guid id)
        => NoContent();
}
