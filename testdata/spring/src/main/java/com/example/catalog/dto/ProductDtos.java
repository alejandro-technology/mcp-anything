package com.example.catalog.dto;

import com.fasterxml.jackson.annotation.JsonIgnore;
import com.fasterxml.jackson.annotation.JsonProperty;
import jakarta.validation.constraints.NotBlank;
import jakarta.validation.constraints.NotNull;
import jakarta.validation.constraints.Positive;
import jakarta.validation.constraints.Size;
import java.math.BigDecimal;
import java.util.List;

public enum ProductCategory {
    ELECTRONICS,
    BOOKS,
    HOME
}

public record CreateProductRequest(
    @NotBlank @Size(min = 2, max = 120) String name,
    @NotNull @Positive BigDecimal price,
    @JsonProperty("category_code") ProductCategory category,
    List<String> tags
) {}

public class UpdateProductRequest {
    /** Updated product title. */
    @NotBlank
    private String title;

    @Positive
    private BigDecimal price;

    @JsonIgnore
    private String internalNote;
}
