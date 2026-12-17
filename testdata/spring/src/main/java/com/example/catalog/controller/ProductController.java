package com.example.catalog.controller;

import com.example.catalog.dto.CreateProductRequest;
import com.example.catalog.dto.ProductCategory;
import com.example.catalog.dto.UpdateProductRequest;
import io.swagger.v3.oas.annotations.Operation;
import io.swagger.v3.oas.annotations.tags.Tag;
import jakarta.servlet.http.HttpServletRequest;
import jakarta.validation.Valid;
import java.util.UUID;
import org.springframework.security.access.prepost.PreAuthorize;
import org.springframework.web.bind.annotation.*;

@RestController
@RequestMapping("/products")
@Tag(name = "products")
@PreAuthorize("isAuthenticated()")
public class ProductController {

    /** List products filtered by category. */
    @GetMapping
    public Object listProducts(
        @RequestParam(required = false) ProductCategory category,
        @RequestParam(defaultValue = "20") int limit
    ) {
        return null;
    }

    @GetMapping("/{id}")
    @Operation(summary = "Get product by ID", description = "Retrieve a single product by UUID")
    public Object getProduct(
        @PathVariable UUID id,
        @RequestHeader("X-Tenant-Id") String tenantId,
        HttpServletRequest req
    ) {
        return null;
    }

    /** Create a new product. */
    @PostMapping
    public Object createProduct(@Valid @RequestBody CreateProductRequest body) {
        return null;
    }

    /** Update an existing product. */
    @PutMapping("/{id}")
    public Object updateProduct(@PathVariable UUID id, @Valid @RequestBody UpdateProductRequest body) {
        return null;
    }

    /** Delete a product. */
    @DeleteMapping("/{id}")
    public void deleteProduct(@PathVariable UUID id) {}
}
