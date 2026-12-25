-- +goose Up
CREATE TABLE mail_servers (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    host text NOT NULL,
    port integer NOT NULL,
    security text NOT NULL,
    username text,
    password_ciphertext bytea,
    from_address text NOT NULL,
    allow_private boolean DEFAULT false NOT NULL,
    private_granted boolean DEFAULT false NOT NULL,
    updated_by_name text NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    workspace_id uuid DEFAULT (current_setting('observebase.workspace_id'::text))::uuid NOT NULL,
    CONSTRAINT mail_servers_pkey PRIMARY KEY (id),
    CONSTRAINT mail_servers_workspace_id_key UNIQUE (workspace_id),
    CONSTRAINT mail_servers_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id),
    CONSTRAINT mail_servers_port_check CHECK (port >= 1 AND port <= 65535),
    CONSTRAINT mail_servers_security_check CHECK (security = ANY (ARRAY['starttls'::text, 'tls'::text, 'none'::text])),
    CONSTRAINT mail_servers_credentials_check CHECK ((username IS NULL) = (password_ciphertext IS NULL)),
    CONSTRAINT mail_servers_clear_credentials_check CHECK (security <> 'none' OR username IS NULL),
    CONSTRAINT mail_servers_private_check CHECK (allow_private OR NOT private_granted)
);

ALTER TABLE mail_servers ENABLE ROW LEVEL SECURITY;

CREATE POLICY mail_servers_workspace ON mail_servers USING ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid)) WITH CHECK ((workspace_id = (current_setting('observebase.workspace_id'::text))::uuid));
