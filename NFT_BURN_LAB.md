# Reserveless NFT burn - isolated candidate

Base: `9dcddf5c9e5a5c84b912d30502eb7f484d95a95b`.
Required build tags: `mintcandy_nft_burn_lab,mintcandy_testnet`.
Native chain: `mintcandy_990098-1`, EVM 990098, tMSP.
This candidate is not a mainnet upgrade or deployment authorization.

- DRC721Reserveless: `burn(uint256)` is owner-only. Creator, approved spender
  and approved operator cannot burn somebody else's NFT.
- DRC1155Reserveless: `burn(uint256,uint256)` burns only the caller's units.
  Quantities are 1..128 per transaction. Larger holdings can be retired in
  multiple transactions.
- Collections must permit burning. Both EVM and native projections must be
  reservless, with an exactly zero native reserve. No MSP or ERC20 is returned.
- Burn logs contain only the expected NFT transfer to zero. Native burn events
  have an empty Return field. The new keeper method makes no bank/refund call.
- Active units and owner indexes are retired atomically with EVM supply changes.
  Lifetime counters, URI and external binding remain as tombstones. In native
  state, active supply is `Minted-Burnt`; Collection.Supply counts indexed IDs.
- Existing reserved NFT paths and the previously tested ERC20-backed NFT
  candidate are unchanged. Original Solidity artifacts are unchanged.

Verification uses real signed App transactions and their replay on four owned
validator processes in a private network namespace. Negative cases include a
real post-execution refusal: mint 128+1 units, attempt burn(129), verify full
rollback, then successfully burn 128 and 1. Four-node genesis also donates one
tMSP to each collection independently of NFT collateral; all donations must
remain untouched by successful and failed burn operations.

Results and exact source/binary hashes are recorded outside the source tree in
`../mintcandy-public-launch/nft-reserveless-burn-review/`.
Test wallet material is restricted to disposable fixtures and is not a
production wallet or a release artifact. No key files are committed.
