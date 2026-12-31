module github.com/radix29/gosqlpackage

go 1.27.4

require (
	github.com/clipperhouse/displaywidth v0.11.0
	github.com/microsoft/go-mssqldb v1.12.0
	github.com/radix29/gokit v0.0.4
	github.com/radix29/gosmo v0.7.2
)

require (
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/golang-sql/civil v0.0.0-20220223132316-b832511892a9 // indirect
	github.com/golang-sql/sqlexp v0.1.0 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/shopspring/decimal v1.6.0 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/crypto v0.62.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)

replace github.com/radix29/gosmo => ../gosmo

replace github.com/radix29/gokit => ../gokit
