package spring

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func TestDetectProject_MavenGradleAndPlainJava(t *testing.T) {
	t.Run("maven spring-boot-starter-web detected", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, dir, "pom.xml", `<project><dependencies><dependency><groupId>org.springframework.boot</groupId><artifactId>spring-boot-starter-web</artifactId></dependency></dependencies></project>`)
		ok, err := NewAnalyzer().Detect(context.Background(), dir)
		if err != nil || !ok {
			t.Fatalf("expected Detect=true, got ok=%v err=%v", ok, err)
		}
	})

	t.Run("gradle spring boot detected", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, dir, "build.gradle.kts", `dependencies { implementation("org.springframework.boot:spring-boot-starter-web") }`)
		ok, err := NewAnalyzer().Detect(context.Background(), dir)
		if err != nil || !ok {
			t.Fatalf("expected Detect=true, got ok=%v err=%v", ok, err)
		}
	})

	t.Run("plain java maven project not detected", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, dir, "pom.xml", `<project><artifactId>plain-cli</artifactId><dependencies><dependency><groupId>com.google.guava</groupId><artifactId>guava</artifactId></dependency></dependencies></project>`)
		writeTestFile(t, dir, "src/main/java/com/example/Main.java", `package com.example; public class Main { public static void main(String[] args) {} }`)
		ok, err := NewAnalyzer().Detect(context.Background(), dir)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if ok {
			t.Fatalf("expected Detect=false for plain Java project")
		}
	})
}

func TestAnalyze_SpringBootControllersAndDTOs(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "pom.xml", `
<project>
  <artifactId>catalog-service</artifactId>
  <name>Catalog Service</name>
  <version>3.1.0</version>
  <description>Product catalog REST API</description>
  <dependencies>
    <dependency>
      <groupId>org.springframework.boot</groupId>
      <artifactId>spring-boot-starter-web</artifactId>
    </dependency>
  </dependencies>
</project>`)
	writeTestFile(t, dir, "src/main/resources/application.yml", `
server:
  port: 8092
  servlet:
    context-path: /api/v1
`)
	writeTestFile(t, dir, "src/main/java/com/example/catalog/dto/ProductDtos.java", `
package com.example.catalog.dto;

import com.fasterxml.jackson.annotation.JsonIgnore;
import com.fasterxml.jackson.annotation.JsonProperty;
import jakarta.validation.constraints.*;
import java.math.BigDecimal;
import java.util.List;

public enum ProductCategory { ELECTRONICS, BOOKS, HOME }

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

	@Email
	private String contactEmail;

	@JsonIgnore
	private String internalFlag;
}
`)
	writeTestFile(t, dir, "src/main/java/com/example/catalog/controller/ProductController.java", `
package com.example.catalog.controller;

import com.example.catalog.dto.*;
import io.swagger.v3.oas.annotations.Operation;
import io.swagger.v3.oas.annotations.tags.Tag;
import jakarta.annotation.security.PermitAll;
import jakarta.servlet.http.HttpServletRequest;
import jakarta.validation.Valid;
import org.springframework.data.domain.Pageable;
import org.springframework.security.access.prepost.PreAuthorize;
import org.springframework.web.bind.annotation.*;
import java.util.Optional;
import java.util.UUID;

@RestController
@RequestMapping("/products")
@Tag(name = "products")
@PreAuthorize("isAuthenticated()")
public class ProductController {

	/** List products with pagination. */
	@GetMapping
	@PermitAll
	public Object listProducts(
		@RequestParam(required = false) ProductCategory category,
		Pageable pageable
	) {
		return null;
	}

	@GetMapping("/{id}")
	@Operation(summary = "Get product by ID", description = "Fetch a single product by UUID")
	public Object getProduct(
		@PathVariable UUID id,
		@RequestHeader("X-Tenant-Id") String tenantId,
		HttpServletRequest req
	) {
		return null;
	}

	@PostMapping
	public Object createProduct(@Valid @RequestBody CreateProductRequest body) {
		return null;
	}

	@RequestMapping(value = "/{id}", method = RequestMethod.DELETE)
	@Deprecated
	public void deleteProduct(@PathVariable UUID id) {}
}
`)

	fixedNow := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	ir, err := NewAnalyzer(WithClock(func() time.Time { return fixedNow })).Analyze(context.Background(), dir)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}

	if ir.Source.SpecFormat != shared.SpecJavaAST || ir.Source.Framework != "spring" {
		t.Fatalf("unexpected source: %+v", ir.Source)
	}
	if ir.API.Name != "catalog-service" || ir.API.Version != "3.1.0" || ir.API.BaseURL != "http://localhost:8092" {
		t.Fatalf("unexpected API info: %+v", ir.API)
	}
	if len(ir.Auth) != 1 || ir.Auth[0].Type != shared.AuthBearer {
		t.Fatalf("expected bearerAuth scheme, got %+v", ir.Auth)
	}
	if len(ir.Tools) != 4 {
		t.Fatalf("expected 4 tools, got %d", len(ir.Tools))
	}

	byPath := map[string]shared.ToolSpec{}
	for _, tl := range ir.Tools {
		byPath[string(tl.HTTP.Method)+" "+tl.HTTP.Path] = tl
	}

	// listProducts: @PermitAll clears class @PreAuthorize, Javadoc captured, Pageable expanded
	listTool := byPath["GET /api/v1/products"]
	if len(listTool.AuthIDs) != 0 {
		t.Fatalf("expected @PermitAll to clear auth, got %v", listTool.AuthIDs)
	}
	if listTool.DescriptionSource != shared.DescriptionJSDoc || listTool.Description != "List products with pagination." {
		t.Fatalf("unexpected javadoc description: %q (%s)", listTool.Description, listTool.DescriptionSource)
	}
	for _, qp := range []string{"category", "page", "size", "sort"} {
		if _, ok := listTool.InputSchema.Properties[qp]; !ok {
			t.Fatalf("expected query param %q from Pageable/RequestParam, got %+v", qp, listTool.InputSchema.Properties)
		}
	}

	// getProduct: UUID path param, X-Tenant-Id header, HttpServletRequest skipped, @Operation used
	getTool := byPath["GET /api/v1/products/{id}"]
	if getTool.Summary != "Get product by ID" || getTool.Description != "Fetch a single product by UUID" {
		t.Fatalf("unexpected @Operation metadata: summary=%q desc=%q", getTool.Summary, getTool.Description)
	}
	if idProp := getTool.InputSchema.Properties["id"]; idProp == nil || idProp.Format != "uuid" {
		t.Fatalf("expected uuid format for id, got %+v", idProp)
	}
	if _, ok := getTool.InputSchema.Properties["req"]; ok {
		t.Fatalf("HttpServletRequest should be skipped")
	}
	if _, ok := getTool.InputSchema.Properties["x_tenant_id"]; !ok {
		t.Fatalf("expected x_tenant_id header param, got %+v", getTool.InputSchema.Properties)
	}

	// createProduct: record DTO with @Size, @Positive, @JsonProperty, enum
	createTool := byPath["POST /api/v1/products"]
	body := createTool.InputSchema.Properties["body"]
	if body == nil || body.Type != shared.TypeObject {
		t.Fatalf("expected object body schema, got %+v", body)
	}
	if nameProp := body.Properties["name"]; nameProp == nil || nameProp.MinLength == nil || *nameProp.MinLength != 2 || nameProp.MaxLength == nil || *nameProp.MaxLength != 120 {
		t.Fatalf("expected @Size(min=2, max=120) on name, got %+v", nameProp)
	}
	if catProp := body.Properties["category_code"]; catProp == nil || len(catProp.Enum) != 3 {
		t.Fatalf("expected category_code enum with 3 values, got %+v", catProp)
	}

	// deleteProduct: @RequestMapping(method = RequestMethod.DELETE) + @Deprecated
	delTool := byPath["DELETE /api/v1/products/{id}"]
	if !delTool.Deprecated || !delTool.Annotations.DestructiveHint {
		t.Fatalf("expected deprecated=true and destructiveHint=true on DELETE, got %+v", delTool)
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
