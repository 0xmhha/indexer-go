package query

// CoreCatalog returns a new catalog of the chain-neutral tables: blocks,
// transactions, receipts, logs, the address index and the ERC-20 and ERC-721
// transfers. Its columns follow the PostgreSQL migrations
// (TestCoreCatalogMatchesSchema).
func CoreCatalog() (*Catalog, error) {
	bigint := func(name string) Column { return Column{Name: name, Kind: KindBigint} }
	integer := func(name string) Column { return Column{Name: name, Kind: KindInteger} }
	bytea := func(name string) Column { return Column{Name: name, Kind: KindBytes} }
	optional := func(name string) Column { return Column{Name: name, Kind: KindBytes, Nullable: true} }
	// The filter columns are empty in rows stored before migration 26 until
	// they are filled.
	added := func(name string, kind Kind) Column { return Column{Name: name, Kind: kind, Nullable: true} }
	encoded := func(name string) Column { return Column{Name: name, Kind: KindBytes, Opaque: true} }
	numeric := func(name string) Column { return Column{Name: name, Kind: KindNumeric} }
	transfers := func(name string, amount Column) Table {
		return Table{Name: name,
			Columns: []Column{bytea("tx_hash"), integer("log_index"), bytea("contract"), bytea("from_addr"),
				bytea("to_addr"), amount, bigint("block_number"), bigint("timestamp")},
			UniqueKeys: [][]string{{"tx_hash", "log_index"}}}
	}
	tables := []Table{
		{Name: "blocks", View: "exec_visible_blocks",
			Columns: []Column{bigint("number"), bytea("hash"), bytea("parent_hash"), bigint("time"),
				bytea("miner"), encoded("data")},
			UniqueKeys: [][]string{{"number"}}},
		{Name: "transactions", View: "exec_visible_transactions",
			Columns: []Column{bytea("hash"), bigint("block_number"), integer("tx_index"), bytea("block_hash"),
				bytea("from_addr"), optional("to_addr"), encoded("data"), added("tx_type", KindInteger),
				added("value", KindNumeric), optional("method_selector")},
			UniqueKeys: [][]string{{"hash"}}},
		{Name: "receipts", View: "exec_visible_receipts",
			Columns: []Column{bytea("tx_hash"), bigint("block_number"), integer("tx_index"), bytea("block_hash"),
				bigint("status"), optional("contract_address"), encoded("data"), added("gas_used", KindNumeric)},
			UniqueKeys: [][]string{{"tx_hash"}}},
		{Name: "logs", View: "exec_visible_logs",
			Columns: []Column{bigint("block_number"), integer("tx_index"), integer("log_index"), bytea("block_hash"),
				bytea("tx_hash"), bytea("address"), optional("topic0"), optional("topic1"), optional("topic2"),
				optional("topic3"), encoded("topics"), encoded("data"), {Name: "removed", Kind: KindBool}},
			UniqueKeys: [][]string{{"block_number", "tx_index", "log_index"}}},
		{Name: "address_transactions",
			Columns:    []Column{bigint("id"), bytea("address"), bytea("tx_hash")},
			UniqueKeys: [][]string{{"id"}}},
		transfers("erc20_transfers", numeric("value")),
		transfers("erc721_transfers", numeric("token_id")),
	}
	on := func(name, left, leftColumn, right, rightColumn string) Join {
		return Join{Name: name, Left: left, Right: right, On: []ColumnPair{{Left: leftColumn, Right: rightColumn}}}
	}
	return NewCatalog(tables, []Join{
		on("transaction_receipt", "transactions", "hash", "receipts", "tx_hash"),
		on("transaction_block", "transactions", "block_number", "blocks", "number"),
		on("receipt_block", "receipts", "block_number", "blocks", "number"),
		on("log_transaction", "logs", "tx_hash", "transactions", "hash"),
		on("log_block", "logs", "block_number", "blocks", "number"),
		on("address_transaction", "address_transactions", "tx_hash", "transactions", "hash"),
		on("erc20_transaction", "erc20_transfers", "tx_hash", "transactions", "hash"),
		on("erc721_transaction", "erc721_transfers", "tx_hash", "transactions", "hash"),
	})
}
