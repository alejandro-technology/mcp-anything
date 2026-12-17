package spring

import (
	"context"
	"encoding/xml"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/irbuilder"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
	"gopkg.in/yaml.v3"
)

// ProjectInfo holds metadata and parsed Java files for a Spring Boot / MVC project.
type ProjectInfo struct {
	RootDir     string
	Name        string
	Title       string
	Version     string
	Description string
	Port        int
	ContextPath string
	JavaFiles   []JavaFile
}

// JavaFile represents a lexed Java source file.
type JavaFile struct {
	RelPath string
	AbsPath string
	Src     string
	Lexed   *LexedFile
}

type pomXML struct {
	ArtifactID   string `xml:"artifactId"`
	Name         string `xml:"name"`
	Version      string `xml:"version"`
	Description  string `xml:"description"`
	Parent       struct {
		GroupID    string `xml:"groupId"`
		ArtifactID string `xml:"artifactId"`
		Version    string `xml:"version"`
	} `xml:"parent"`
	Dependencies struct {
		Dependency []struct {
			GroupID    string `xml:"groupId"`
			ArtifactID string `xml:"artifactId"`
		} `xml:"dependency"`
	} `xml:"dependencies"`
}

var (
	gradleRootNameRe = regexp.MustCompile(`(?m)rootProject\.name\s*=\s*['"]([^'"]+)['"]`)
	gradleVersionRe  = regexp.MustCompile(`(?m)^\s*version\s*=\s*['"]([^'"]+)['"]`)
)

// DetectProject reports whether rootDir contains a Spring Boot / Spring Web MVC project.
func DetectProject(ctx context.Context, rootDir string) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return false, shared.WrapErr(shared.KindInternal, "spring.detect", err, "context canceled")
	}

	buildFiles, _, javaFiles, err := collectFiles(ctx, rootDir)
	if err != nil {
		return false, err
	}

	for _, p := range buildFiles {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if hasSpringDependency(filepath.Base(p), data) {
			return true, nil
		}
	}

	for _, p := range javaFiles {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		s := string(data)
		if strings.Contains(s, "@SpringBootApplication") ||
			strings.Contains(s, "@RestController") ||
			strings.Contains(s, "org.springframework.web.bind.annotation") {
			return true, nil
		}
	}
	return false, nil
}

// InspectProject reads pom.xml / build.gradle, application.yml / properties, and *.java files.
func InspectProject(ctx context.Context, rootDir string) (*ProjectInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, shared.WrapErr(shared.KindInternal, "spring.inspect", err, "context canceled")
	}

	buildFiles, resFiles, javaPaths, err := collectFiles(ctx, rootDir)
	if err != nil {
		return nil, shared.WrapErr(shared.KindIO, "spring.inspect", err, "walk project directory")
	}

	info := &ProjectInfo{
		RootDir: rootDir,
		Version: shared.DefaultAPIVersion,
		Port:    8080,
	}

	for _, p := range buildFiles {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		base := strings.ToLower(filepath.Base(p))
		if base == "pom.xml" {
			var pom pomXML
			if err := xml.Unmarshal(data, &pom); err == nil {
				if info.Name == "" {
					info.Name = strings.TrimSpace(pom.ArtifactID)
				}
				if info.Title == "" {
					info.Title = strings.TrimSpace(pom.Name)
				}
				if pom.Version != "" && info.Version == shared.DefaultAPIVersion {
					info.Version = strings.TrimSpace(pom.Version)
				}
				if info.Description == "" {
					info.Description = strings.TrimSpace(pom.Description)
				}
			}
		} else if strings.HasPrefix(base, "settings.gradle") {
			if info.Name == "" {
				if m := gradleRootNameRe.FindSubmatch(data); len(m) == 2 {
					info.Name = string(m[1])
				}
			}
		} else if strings.HasPrefix(base, "build.gradle") {
			if info.Version == shared.DefaultAPIVersion {
				if m := gradleVersionRe.FindSubmatch(data); len(m) == 2 {
					info.Version = string(m[1])
				}
			}
		}
	}

	for _, p := range resFiles {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		base := strings.ToLower(filepath.Base(p))
		switch base {
		case "application.properties":
			parsePropertiesConfig(string(data), info)
		case "application.yml", "application.yaml":
			parseYAMLConfig(data, info)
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
			info.Title = "Spring Boot API"
		}
	}
	if info.Description == "" {
		info.Description = "MCP server generated from local Java (Spring Boot) project " + info.Title + "."
	}

	sort.Strings(javaPaths)
	for _, abs := range javaPaths {
		if err := ctx.Err(); err != nil {
			return nil, shared.WrapErr(shared.KindInternal, "spring.inspect", err, "context canceled")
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
		info.JavaFiles = append(info.JavaFiles, JavaFile{
			RelPath: filepath.ToSlash(rel),
			AbsPath: abs,
			Src:     src,
			Lexed:   Tokenize(src),
		})
	}

	return info, nil
}

func hasSpringDependency(filename string, data []byte) bool {
	lower := strings.ToLower(filename)
	s := string(data)
	if lower == "pom.xml" {
		var pom pomXML
		if err := xml.Unmarshal(data, &pom); err == nil {
			if strings.Contains(pom.Parent.GroupID, "org.springframework.boot") {
				return true
			}
			for _, d := range pom.Dependencies.Dependency {
				if strings.Contains(d.ArtifactID, "spring-boot-starter-web") ||
					strings.Contains(d.ArtifactID, "spring-webmvc") ||
					strings.Contains(d.ArtifactID, "spring-webflux") ||
					strings.Contains(d.GroupID, "org.springframework.boot") {
					return true
				}
			}
		}
	}
	return strings.Contains(s, "spring-boot-starter-web") ||
		strings.Contains(s, "spring-boot-starter-webflux") ||
		strings.Contains(s, "spring-webmvc") ||
		strings.Contains(s, "org.springframework.boot")
}

func collectFiles(ctx context.Context, rootDir string) (buildFiles, resFiles, javaFiles []string, err error) {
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
			case ".git", "target", "build", ".gradle", ".idea", "node_modules", "out":
				return filepath.SkipDir
			}
			// Skip src/test
			slash := filepath.ToSlash(path)
			if strings.HasSuffix(slash, "/src/test") {
				return filepath.SkipDir
			}
			return nil
		}
		lower := strings.ToLower(name)
		switch lower {
		case "pom.xml", "build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts":
			buildFiles = append(buildFiles, path)
		case "application.properties", "application.yml", "application.yaml":
			resFiles = append(resFiles, path)
		default:
			if strings.HasSuffix(lower, ".java") {
				javaFiles = append(javaFiles, path)
			}
		}
		return nil
	})
	return buildFiles, resFiles, javaFiles, err
}

func parsePropertiesConfig(raw string, info *ProjectInfo) {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "!") {
			continue
		}
		idx := strings.IndexAny(line, "=:")
		if idx <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:idx])
		v := strings.TrimSpace(line[idx+1:])
		switch k {
		case "server.port":
			if p, err := strconv.Atoi(v); err == nil && p > 0 {
				info.Port = p
			}
		case "server.servlet.context-path":
			if v != "" {
				info.ContextPath = v
			}
		case "spring.application.name":
			if info.Name == "" && v != "" {
				info.Name = v
			}
		}
	}
}

func parseYAMLConfig(data []byte, info *ProjectInfo) {
	var cfg struct {
		Server struct {
			Port    int `yaml:"port"`
			Servlet struct {
				ContextPath string `yaml:"context-path"`
			} `yaml:"servlet"`
		} `yaml:"server"`
		Spring struct {
			Application struct {
				Name string `yaml:"name"`
			} `yaml:"application"`
		} `yaml:"spring"`
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return
	}
	if cfg.Server.Port > 0 {
		info.Port = cfg.Server.Port
	}
	if cfg.Server.Servlet.ContextPath != "" {
		info.ContextPath = cfg.Server.Servlet.ContextPath
	}
	if info.Name == "" && cfg.Spring.Application.Name != "" {
		info.Name = cfg.Spring.Application.Name
	}
}
