-- +goose Up
ALTER TABLE datasources DROP CONSTRAINT datasources_type_check;
ALTER TABLE datasources ADD CONSTRAINT datasources_type_check
  CHECK (type IN ('prometheus', 'clickhouse', 'loki', 'tempo', 'jaeger', 'elasticsearch', 'opensearch', 'grafana', 'mcp'));
