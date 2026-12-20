module github.com/homecore/homecore/modules/mail

go 1.26.0

require (
	github.com/emersion/go-imap/v2 v2.0.0-beta.4
	github.com/emersion/go-message v0.18.2
	github.com/google/uuid v1.6.0
	github.com/homecore/homecore/sdk/go v0.0.0
	github.com/jackc/pgx/v5 v5.7.2
	github.com/microcosm-cc/bluemonday v1.0.27
	github.com/nats-io/nats.go v1.39.1
)

require (
	github.com/aymerick/douceur v0.2.0 // indirect
	github.com/emersion/go-sasl v0.0.0-20231106173351-e73c9f7bad43 // indirect
	github.com/gorilla/css v1.0.1 // indirect
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/puddle/v2 v2.2.2 // indirect
	github.com/klauspost/compress v1.20.2 // indirect
	github.com/kr/pretty v0.3.1 // indirect
	github.com/nats-io/nkeys v0.4.9 // indirect
	github.com/nats-io/nuid v1.0.1 // indirect
	github.com/rogpeppe/go-internal v1.16.0 // indirect
	github.com/stretchr/testify v1.12.1 // indirect
	golang.org/x/crypto v0.59.0 // indirect
	golang.org/x/net v0.62.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)

replace github.com/homecore/homecore/sdk/go => ../../sdk/go
