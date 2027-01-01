package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// shippedLocalEnv is the folder gofi init copies to a project's
// ops/localstack/.
var shippedLocalEnv = filepath.Join("..", "..", "..", "env", "localstack")

type composeFile struct {
	Services map[string]struct {
		Volumes []string `yaml:"volumes"`
		Extends struct {
			File    string `yaml:"file"`
			Service string `yaml:"service"`
		} `yaml:"extends"`
		DependsOn   any `yaml:"depends_on"`
		Environment any `yaml:"environment"`
	} `yaml:"services"`
	Volumes map[string]any `yaml:"volumes"`
}

func readCompose(t *testing.T, name string) composeFile {
	t.Helper()
	var c composeFile
	if err := yaml.Unmarshal([]byte(readFile(t, filepath.Join(shippedLocalEnv, name))), &c); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(c.Services) == 0 {
		t.Fatalf("%s has no service", name)
	}
	return c
}

// Every project starts from these files: one that does not parse, or that
// names a service, a volume or a file that is not there, breaks the local
// environment of all of them. init copies the files of the folder and none of
// its subfolders, so what a service mounts has to be beside the compose file.
func TestTheShippedLocalEnvironmentHoldsTogether(t *testing.T) {
	entries, err := os.ReadDir(shippedLocalEnv)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			t.Errorf("%s is a folder: init would not copy it", e.Name())
		}
		if ext := filepath.Ext(e.Name()); ext == ".yml" || ext == ".yaml" {
			var any map[string]any
			if err := yaml.Unmarshal([]byte(readFile(t, filepath.Join(shippedLocalEnv, e.Name()))), &any); err != nil {
				t.Errorf("%s: %v", e.Name(), err)
			}
		}
	}

	base := readCompose(t, "docker-compose.yml")
	for _, name := range []string{"docker-compose.yml", "docker-compose.aws.yml"} {
		c := readCompose(t, name)
		for id, s := range c.Services {
			if s.Extends.Service != "" {
				from, ok := base.Services[s.Extends.Service]
				if s.Extends.File != "docker-compose.yml" || !ok {
					t.Errorf("%s: %s extends %s of %s, which is not there", name, id, s.Extends.Service, s.Extends.File)
					continue
				}
				s = from
			}
			if deps, ok := s.DependsOn.(map[string]any); ok {
				for dep := range deps {
					if _, ok := c.Services[dep]; !ok {
						t.Errorf("%s: %s depends on %s, which is not there", name, id, dep)
					}
				}
			}
			for _, v := range s.Volumes {
				src, _, _ := strings.Cut(v, ":")
				switch {
				case strings.HasPrefix(src, "./"):
					if _, err := os.Stat(filepath.Join(shippedLocalEnv, src)); err != nil {
						t.Errorf("%s: %s mounts %s: %v", name, id, src, err)
					}
				case !strings.HasPrefix(src, "/"):
					if _, ok := c.Volumes[src]; !ok {
						t.Errorf("%s: %s uses the volume %s, which is not declared", name, id, src)
					}
				}
			}
		}
	}
}

// The .env a project starts with opens the database of the compose file.
func TestTheShippedEnvMatchesTheLocalDatabase(t *testing.T) {
	env := map[string]string{}
	for _, line := range strings.Split(readFile(t, filepath.Join(shippedLocalEnv, envExampleFile)), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok && !strings.HasPrefix(line, "#") {
			env[k] = v
		}
	}
	vars, _ := readCompose(t, "docker-compose.yml").Services["postgres"].Environment.([]any)
	if len(vars) == 0 {
		t.Fatal("the postgres service sets no variable")
	}
	for _, v := range vars {
		k, want, _ := strings.Cut(v.(string), "=")
		key := map[string]string{"POSTGRES_DB": "DATABASE_NAME", "POSTGRES_USER": "DATABASE_USER", "POSTGRES_PASSWORD": "DATABASE_PASSWORD"}[k]
		if key != "" && env[key] != want {
			t.Errorf("%s=%s, and the container has %s=%s", key, env[key], k, want)
		}
	}
	if env["DATABASE_SSL_MODE"] != "disable" {
		t.Errorf("DATABASE_SSL_MODE=%s, and the container has no TLS", env["DATABASE_SSL_MODE"])
	}
}
