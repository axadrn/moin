package daemon

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/axadrn/moin/protocol"
	"gopkg.in/yaml.v3"
)

func checkSourceFiles(app, src string, config map[string]any) error {
	services, _ := config["services"].(map[string]any)
	for _, name := range sortedKeys(services) {
		service, _ := services[name].(map[string]any)
		if err := checkServiceSourceFiles(app, src, name, service); err != nil {
			return err
		}
	}
	return nil
}

func checkServiceSourceFiles(app, src, name string, service map[string]any) error {
	files, ok := envFilePaths(service)
	if !ok {
		return fmt.Errorf("service %s: env_file is not a list of files, so the server refuses it", name)
	}
	for _, file := range files {
		if strings.Contains(file, "$") {
			return fmt.Errorf("service %s: env_file %s takes a variable, so the server refuses it: name the file", name, file)
		}
		if !within(resolved(src), resolved(file)) {
			return fmt.Errorf("service %s: env_file %s is not in the app's source, so the server refuses it", name, file)
		}
	}
	if missing := missingEnvFile(src, service); missing != "" {
		relative, _ := filepath.Rel(resolved(src), resolved(missing))
		return fmt.Errorf("service %s reads %s, which is not in your commit. Send its values with `%s` and write `env_file: .env`: it gives the service every value of the server", name, relative, appCommand(app, "env", "set", "--file", relative))
	}
	return nil
}

func (a *apps) useServerEnv(app, src string, config map[string]any) (missing []string) {
	services, _ := config["services"].(map[string]any)
	for _, item := range services {
		service, _ := item.(map[string]any)
		files, ok := envFilePaths(service)
		if !ok || !slices.ContainsFunc(files, func(file string) bool { return isDotEnv(src, file) }) {
			continue
		}
		service["env_file"] = serverEnvFiles(src, service["env_file"].([]any), a.envFile(app))
		missing = append(missing, slices.DeleteFunc(files, func(file string) bool { return !isDotEnv(src, file) || exists(file) })...)
	}
	return missing
}

func writeEmpty(files []string) error {
	for _, file := range files {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func isDotEnv(src, file string) bool {
	return filepath.Base(file) == ".env" && within(src, filepath.Clean(file))
}

func serverEnvFiles(src string, files []any, server string) []any {
	list := []any{}
	for _, item := range files {
		path, _ := envFilePath(item)
		if !isDotEnv(src, path) {
			list = append(list, item)
			continue
		}
		if exists(path) {
			list = append(list, item)
		}
		list = append(list, server)
	}
	return list
}

func (a *apps) checkVariables(from appSource, name string, config map[string]any) error {
	known, err := a.env(from.app)
	if err != nil {
		return err
	}
	committed, err := readEnvFile(filepath.Join(filepath.Dir(from.src), ".env"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("the .env in your commit: %w", err)
	}
	missing := map[string]bool{}
	for _, part := range topParts {
		walkStrings(config[part], func(text string) {
			for _, variable := range neededVariables(text) {
				_, set := known[variable]
				_, inCommit := committed[variable]
				if !set && !inCommit {
					missing[variable] = true
				}
			}
		})
	}
	if len(missing) == 0 {
		return nil
	}
	names := slices.Sorted(maps.Keys(missing))
	if slices.Contains(names, protocol.TagVar) {
		return fmt.Errorf("%s uses %s, which is set only when follow: uses a tag, like tag: v*", name, protocol.TagVar)
	}
	return fmt.Errorf("%s needs %s, which the server does not have. Set it with `%s`, then try again", name, strings.Join(names, ", "), appCommand(from.app, append([]string{"env", "set"}, names...)...))
}

var variablePattern = regexp.MustCompile(`^(?:\$\$|\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\$([A-Za-z_][A-Za-z0-9_]*))`)

func neededVariables(text string) []string {
	names := []string{}
	for {
		start := strings.Index(text, "$")
		if start < 0 {
			return names
		}
		text = text[start:]
		if match := variablePattern.FindStringSubmatch(text); match != nil {
			if name := match[1] + match[2]; name != "" {
				names = append(names, name)
			}
			text = text[len(match[0]):]
			continue
		}
		text = text[variableEnd(text):]
	}
}

func variableEnd(text string) int {
	if !strings.HasPrefix(text, "${") {
		return 1
	}
	depth := 0
	for i, char := range text {
		switch char {
		case '{':
			depth++
		case '}':
			depth--
		}
		if i > 1 && depth == 0 {
			return i + 1
		}
	}
	return len(text)
}

func missingEnvFile(src string, service map[string]any) string {
	items, _ := service["env_file"].([]any)
	for _, item := range items {
		file, _ := item.(map[string]any)
		path, _ := file["path"].(string)
		if required, ok := file["required"].(bool); path == "" || isDotEnv(src, path) || ok && !required {
			continue
		}
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return path
		}
	}
	return ""
}

func envFilePaths(service map[string]any) ([]string, bool) {
	value, found := service["env_file"]
	items, isList := value.([]any)
	if found && !isList {
		return nil, false
	}
	paths := make([]string, 0, len(items))
	for _, item := range items {
		path, ok := envFilePath(item)
		if !ok {
			return nil, false
		}
		paths = append(paths, path)
	}
	return paths, true
}

func envFilePath(item any) (string, bool) {
	switch file := item.(type) {
	case string:
		return file, true
	case map[string]any:
		path, ok := file["path"].(string)
		return path, ok
	default:
		return "", false
	}
}

type composeIncludeService struct {
	Extends   any `yaml:"extends"`
	LabelFile any `yaml:"label_file"`
}

type composeIncludeDoc struct {
	Include  any                              `yaml:"include"`
	Services map[string]composeIncludeService `yaml:"services"`
}

func refuseIncludes(file, name string) error {
	reader, err := os.Open(file)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	defer reader.Close()
	decoder := yaml.NewDecoder(reader)
	for {
		var document composeIncludeDoc
		err := decoder.Decode(&document)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if err := checkIncludeDoc(name, document); err != nil {
			return err
		}
	}
}

func checkIncludeDoc(file string, document composeIncludeDoc) error {
	if document.Include != nil {
		return fmt.Errorf("%s: include is not allowed, so the server refuses it: put the services in one compose file", file)
	}
	for name, service := range document.Services {
		if extends, ok := service.Extends.(map[string]any); ok && extends["file"] != nil {
			return fmt.Errorf("%s: service %s extends another file, so the server refuses it: extend a service of the same file", file, name)
		}
		if service.LabelFile != nil {
			return fmt.Errorf("%s: service %s has a label_file, so the server refuses it: write the labels in the compose file", file, name)
		}
	}
	return nil
}
