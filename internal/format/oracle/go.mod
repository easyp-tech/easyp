// Test oracle for easyp format: the protocompile commit pinned by the
// reference buf (internal/format/reference/reference.json). A separate module
// so protocompile never enters EasyP's build list.
module github.com/easyp-tech/easyp/internal/format/oracle

go 1.26.7

require (
	github.com/bufbuild/protocompile v0.14.2-0.20261020145055-56248e843b50
	github.com/easyp-tech/easyp v0.0.0-00010101000000-000000000000
	github.com/easyp-tech/easyprotoc v0.3.0
	github.com/stretchr/testify v1.11.1
)

require (
	github.com/davecgh/go-spew v1.1.1 // indirect
	github.com/kr/text v0.2.0 // indirect
	github.com/petermattis/goid v0.0.0-20260716134002-a9b348f0a2b9 // indirect
	github.com/pmezard/go-difflib v1.0.0 // indirect
	github.com/rivo/uniseg v0.4.7 // indirect
	github.com/tidwall/btree v1.8.1 // indirect
	golang.org/x/exp v0.0.0-20260709172345-9ea1abe57597 // indirect
	golang.org/x/sync v0.22.0 // indirect
	google.golang.org/protobuf v1.36.13-0.20261016172727-e9ee2a76ab8e // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)

replace github.com/easyp-tech/easyp => ../../..
