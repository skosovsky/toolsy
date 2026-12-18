module github.com/skosovsky/toolsy/contracts/openapi

go 1.27.5

require (
	github.com/getkin/kin-openapi v0.154.0
	github.com/skosovsky/toolsy v0.0.0
	github.com/skosovsky/toolsy/toolkits/httptool v0.0.0
)

require (
	github.com/go-openapi/jsonpointer v1.0.4 // indirect
	github.com/google/jsonschema-go v0.4.4 // indirect
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3 // indirect
	go.yaml.in/yaml/v4 v4.0.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)

replace (
	github.com/skosovsky/toolsy => ../..
	github.com/skosovsky/toolsy/toolkits/httptool => ../../toolkits/httptool
)
