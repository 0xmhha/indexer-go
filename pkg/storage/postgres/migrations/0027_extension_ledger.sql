-- The ledger of extension migrations (extensions.go): tables whose shape
-- changes apart from the core releases are created by their owner's
-- migrations, counted per namespace. It describes the schema, not chain
-- data, so reindexing keeps it and undo does not track it.
CREATE TABLE schema_extension_migrations (
    namespace  text NOT NULL,
    version    integer NOT NULL,
    name       text NOT NULL,
    checksum   bytea NOT NULL,
    applied_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (namespace, version)
);
