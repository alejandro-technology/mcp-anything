using System.ComponentModel.DataAnnotations;
using System.Text.Json.Serialization;

namespace OrdersApi.Models;

public enum OrderStatus
{
    Pending,
    Confirmed,
    Shipped
}

public record OrderItemDto(
    [property: Required] string Sku,
    [property: Range(1, 500)] int Quantity
);

public class CreateOrderRequest
{
    /// <summary>Customer email for order confirmation.</summary>
    [Required, EmailAddress]
    [JsonPropertyName("customer_email")]
    public string CustomerEmail { get; set; } = string.Empty;

    public OrderStatus Status { get; set; } = OrderStatus.Pending;

    public List<OrderItemDto> Items { get; set; } = new();
}

public record CreateCustomerRequest(
    [property: Required, StringLength(100, MinimumLength = 2)] string Name,
    [property: Required, EmailAddress] string Email
);
