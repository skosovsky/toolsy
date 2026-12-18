module github.com/skosovsky/toolsy/agents

go 1.27.5

require (
	github.com/skosovsky/toolsy v0.0.0
	github.com/skosovsky/toolsy/toolkits/httptool v0.0.0
	github.com/stretchr/testify v1.12.1
	go.yaml.in/yaml/v4 v4.0.0
)

require (
	github.com/google/jsonschema-go v0.4.4 // indirect
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/text v0.45.0 // indirect
)

replace (
	github.com/skosovsky/toolsy => ../
	github.com/skosovsky/toolsy/toolkits/httptool => ../toolkits/httptool
)
