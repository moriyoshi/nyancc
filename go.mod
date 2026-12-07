module github.com/nyanjit/nyancc

go 1.26.0

require (
	github.com/ebitengine/purego v0.12.0-alpha.2
	github.com/moriyoshi/bao v0.0.10-0.20261208222726-b19ac683ac77
	github.com/moriyoshi/nyanjit v0.0.0
	github.com/moriyoshi/nyanjit/backend v0.0.0
	golang.org/x/sys v0.31.0
	golang.org/x/text v0.36.0
)

replace github.com/moriyoshi/nyanjit => ../nyanjit

replace github.com/moriyoshi/nyanjit/backend => ../nyanjit/backend
