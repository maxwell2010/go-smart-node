module mintcandy/bsc-core

go 1.26.1

require (
	github.com/ethereum/go-ethereum v1.15.0
	github.com/supranational/blst v0.3.14
)

require (
	github.com/holiman/uint256 v1.3.2 // indirect
	golang.org/x/crypto v0.36.0 // indirect
	golang.org/x/sys v0.31.0 // indirect
)

replace github.com/ethereum/go-ethereum => ../../third_party/cosmos-geth
