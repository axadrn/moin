package daemon

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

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
	if missing := missingEnvFile(service); missing != "" {
		relative, _ := filepath.Rel(resolved(src), resolved(missing))
		return fmt.Errorf("service %s reads %s, which is not in your commit. Send its values with `%s`, then, in compose.yml, name each one the service needs under environment, like `API_KEY: ${API_KEY}`, and drop the env_file line", name, relative, appCommand(app, "env", "set", "--file", relative))
	}
	return nil
}

func missingEnvFile(service map[string]any) string {
	items, _ := service["env_file"].([]any)
	for _, item := range items {
		file, _ := item.(map[string]any)
		path, _ := file["path"].(string)
		if required, ok := file["required"].(bool); path == "" || ok && !required {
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

func refuseIncludes(file string) error {
	reader, err := os.Open(file)
	if err != nil {
		return fmt.Errorf("compose.yml: %w", err)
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
			return fmt.Errorf("compose.yml: %w", err)
		}
		if err := checkIncludeDoc(document); err != nil {
			return err
		}
	}
}

func checkIncludeDoc(document composeIncludeDoc) error {
	if document.Include != nil {
		return errors.New("compose.yml: include is not allowed, so the server refuses it: put the services in one compose file")
	}
	for name, service := range document.Services {
		if extends, ok := service.Extends.(map[string]any); ok && extends["file"] != nil {
			return fmt.Errorf("compose.yml: service %s extends another file, so the server refuses it: extend a service of the same file", name)
		}
		if service.LabelFile != nil {
			return fmt.Errorf("compose.yml: service %s has a label_file, so the server refuses it: write the labels in the compose file", name)
		}
	}
	return nil
}
