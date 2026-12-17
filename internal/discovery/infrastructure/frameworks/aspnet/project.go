package aspnet

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/irbuilder"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// ProjectInfo holds metadata and parsed C# files for an ASP.NET Core project.
type ProjectInfo struct {
	RootDir     string
	Name        string
	Title       string
	Version     string
	Description string
	Port        int
	CSFiles     []CSFile
}

// CSFile represents a lexed C# source file.
type CSFile struct {
	RelPath string
	AbsPath string
	Src     string
	Lexed   *LexedFile
}

type csprojXML struct {
	Sdk            string              `xml:"Sdk,attr"`
	PropertyGroups []csprojPropGroup   `xml:"PropertyGroup"`
	ItemGroups     []csprojItemGroup   `xml:"ItemGroup"`
}

type csprojPropGroup struct {
	AssemblyName  string `xml:"AssemblyName"`
	RootNamespace string `xml:"RootNamespace"`
	PackageId     string `xml:"PackageId"`
	Title         string `xml:"Title"`
	Version       string `xml:"Version"`
	Description   string `xml:"Description"`
}

type csprojItemGroup struct {
	PackageReferences   []csprojRef `xml:"PackageReference"`
	FrameworkReferences []csprojRef `xml:"FrameworkReference"`
}

type csprojRef struct {
	Include string `xml:"Include,attr"`
}

var (
	urlsRe       = regexp.MustCompile(`https?://[^;"'\s]+:(\d+)`)
	programURLRe = regexp.MustCompile(`(?i)(?:app\.Urls\.Add|app\.Run)\s*\(\s*"https?://[^:"]+:(\d+)`)
)

// DetectProject reports whether rootDir contains an ASP.NET Core project.
func DetectProject(ctx context.Context, rootDir string) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return false, shared.WrapErr(shared.KindInternal, "aspnet.detect", err, "context canceled")
	}

	csprojFiles, csFiles, err := collectFiles(ctx, rootDir)
	if err != nil {
		return false, err
	}

	hasCsproj := len(csprojFiles) > 0
	for _, p := range csprojFiles {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if isAspNetCsproj(data) {
			return true, nil
		}
	}

	// If .csproj files exist and none reference ASP.NET Core, check if any .cs file
	// explicitly uses AspNetCore (e.g., library or shared project); plain console
	// apps with Microsoft.NET.Sdk and no AspNetCore code return false.
	for _, p := range csFiles {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		s := string(data)
		if strings.Contains(s, "Microsoft.AspNetCore") ||
			strings.Contains(s, "[ApiController]") ||
			strings.Contains(s, "WebApplication.CreateBuilder") {
			return true, nil
		}
	}
	_ = hasCsproj
	return false, nil
}

// InspectProject reads .csproj, launchSettings.json, appsettings.json, and all .cs files.
func InspectProject(ctx context.Context, rootDir string) (*ProjectInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, shared.WrapErr(shared.KindInternal, "aspnet.inspect", err, "context canceled")
	}

	csprojFiles, csPaths, err := collectFiles(ctx, rootDir)
	if err != nil {
		return nil, shared.WrapErr(shared.KindIO, "aspnet.inspect", err, "walk project directory")
	}

	info := &ProjectInfo{
		RootDir: rootDir,
		Version: shared.DefaultAPIVersion,
		Port:    5000,
	}

	for _, p := range csprojFiles {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var proj csprojXML
		if err := xml.Unmarshal(data, &proj); err == nil {
			for _, pg := range proj.PropertyGroups {
				if info.Name == "" {
					info.Name = firstNonEmpty(pg.AssemblyName, pg.PackageId, pg.RootNamespace)
				}
				if info.Title == "" {
					info.Title = strings.TrimSpace(pg.Title)
				}
				if pg.Version != "" && info.Version == shared.DefaultAPIVersion {
					info.Version = strings.TrimSpace(pg.Version)
				}
				if info.Description == "" {
					info.Description = strings.TrimSpace(pg.Description)
				}
			}
		}
		if info.Name == "" {
			base := filepath.Base(p)
			info.Name = strings.TrimSuffix(base, filepath.Ext(base))
		}
	}

	if info.Name == "" {
		if abs, err := filepath.Abs(rootDir); err == nil {
			info.Name = filepath.Base(abs)
		} else {
			info.Name = filepath.Base(rootDir)
		}
	}
	if info.Title == "" {
		info.Title = irbuilder.HumanizeTitle(info.Name)
		if info.Title == "" {
			info.Title = "ASP.NET Core API"
		}
	}
	if info.Description == "" {
		info.Description = "MCP server generated from local C# (ASP.NET Core) project " + info.Title + "."
	}

	// Detect port from launchSettings.json, appsettings.json, or Program.cs.
	if port := detectLaunchSettingsPort(rootDir); port > 0 {
		info.Port = port
	} else if port := detectAppSettingsPort(rootDir); port > 0 {
		info.Port = port
	}

	sort.Strings(csPaths)
	for _, abs := range csPaths {
		if err := ctx.Err(); err != nil {
			return nil, shared.WrapErr(shared.KindInternal, "aspnet.inspect", err, "context canceled")
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			continue
		}
		src := string(data)
		rel, err := filepath.Rel(rootDir, abs)
		if err != nil {
			rel = abs
		}
		rel = filepath.ToSlash(rel)
		if info.Port == 5000 {
			if m := programURLRe.FindStringSubmatch(src); len(m) == 2 {
				if p, err := strconv.Atoi(m[1]); err == nil && p > 0 {
					info.Port = p
				}
			}
		}
		info.CSFiles = append(info.CSFiles, CSFile{
			RelPath: rel,
			AbsPath: abs,
			Src:     src,
			Lexed:   Tokenize(src),
		})
	}

	return info, nil
}

func isAspNetCsproj(data []byte) bool {
	var proj csprojXML
	if err := xml.Unmarshal(data, &proj); err == nil {
		if strings.Contains(proj.Sdk, "Microsoft.NET.Sdk.Web") {
			return true
		}
		for _, ig := range proj.ItemGroups {
			for _, fr := range ig.FrameworkReferences {
				if strings.EqualFold(fr.Include, "Microsoft.AspNetCore.App") {
					return true
				}
			}
			for _, pr := range ig.PackageReferences {
				if strings.HasPrefix(pr.Include, "Microsoft.AspNetCore") ||
					strings.HasPrefix(pr.Include, "Swashbuckle.AspNetCore") {
					return true
				}
			}
		}
	}
	return strings.Contains(string(data), "Microsoft.NET.Sdk.Web")
}

func collectFiles(ctx context.Context, rootDir string) (csprojFiles, csFiles []string, err error) {
	err = filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			switch strings.ToLower(name) {
			case "bin", "obj", ".git", ".vs", "node_modules", "packages", "dist", "build", "out":
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		switch ext {
		case ".csproj":
			csprojFiles = append(csprojFiles, path)
		case ".cs":
			csFiles = append(csFiles, path)
		}
		return nil
	})
	return csprojFiles, csFiles, err
}

func detectLaunchSettingsPort(rootDir string) int {
	candidates := []string{
		filepath.Join(rootDir, "Properties", "launchSettings.json"),
		filepath.Join(rootDir, "properties", "launchSettings.json"),
	}
	for _, p := range candidates {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var ls struct {
			Profiles map[string]struct {
				ApplicationURL string `json:"applicationUrl"`
			} `json:"profiles"`
		}
		if err := json.Unmarshal(data, &ls); err != nil {
			continue
		}
		var keys []string
		for k := range ls.Profiles {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if port := extractHTTPPort(ls.Profiles[k].ApplicationURL); port > 0 {
				return port
			}
		}
	}
	return 0
}

func detectAppSettingsPort(rootDir string) int {
	data, err := os.ReadFile(filepath.Join(rootDir, "appsettings.json"))
	if err != nil {
		return 0
	}
	if m := urlsRe.FindStringSubmatch(string(data)); len(m) == 2 {
		if p, err := strconv.Atoi(m[1]); err == nil && p > 0 {
			return p
		}
	}
	return 0
}

func extractHTTPPort(raw string) int {
	var fallback int
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		u, err := url.Parse(part)
		if err != nil {
			continue
		}
		p, err := strconv.Atoi(u.Port())
		if err != nil || p <= 0 {
			continue
		}
		if u.Scheme == "http" {
			return p
		}
		if fallback == 0 {
			fallback = p
		}
	}
	return fallback
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
