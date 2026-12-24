CREATE SETTINGS PROFILE IF NOT EXISTS observebase_ro_profile SETTINGS
    readonly = 2 CONST,
    max_execution_time = 30 MIN 1 MAX 300,
    max_result_rows = 10000 MIN 1 MAX 1000000,
    max_result_bytes = 104857600 MIN 1 MAX 1073741824,
    result_overflow_mode = 'throw' CONST;

CREATE USER IF NOT EXISTS observebase_ro IDENTIFIED WITH sha256_password BY 'observebase'
    SETTINGS PROFILE 'observebase_ro_profile';

GRANT SELECT ON otel.* TO observebase_ro;

CREATE TABLE otel.otel_logs (
    Timestamp DateTime64(9), TraceId String, SpanId String,
    SeverityText LowCardinality(String), ServiceName LowCardinality(String), Body String,
    ResourceAttributes Map(LowCardinality(String), String), LogAttributes Map(LowCardinality(String), String)
) ENGINE = MergeTree ORDER BY (ServiceName, Timestamp);

CREATE TABLE otel.otel_traces (
    Timestamp DateTime64(9), TraceId String, SpanId String, ParentSpanId String,
    SpanName LowCardinality(String), SpanKind LowCardinality(String), ServiceName LowCardinality(String),
    ResourceAttributes Map(LowCardinality(String), String), SpanAttributes Map(LowCardinality(String), String),
    Duration UInt64, StatusCode LowCardinality(String), StatusMessage String,
    Events Nested (Timestamp DateTime64(9), Name LowCardinality(String), Attributes Map(LowCardinality(String), String)),
    Links Nested (TraceId String, SpanId String, TraceState String, Attributes Map(LowCardinality(String), String))
) ENGINE = MergeTree ORDER BY (ServiceName, SpanName, Timestamp);

INSERT INTO otel.otel_logs VALUES
    (now64(9) - INTERVAL 10 MINUTE, '5b8efff798038103d269b633813fc60c', '1111111111111111', 'ERROR', 'checkout', 'payment declined for order 1', map('host','a'), map('region','eu')),
    (now64(9) - INTERVAL 9 MINUTE, '5b8efff798038103d269b633813fc60c', '2222222222222222', 'ERROR', 'checkout', 'payment declined for order 2', map('host','a'), map('region','eu')),
    (now64(9) - INTERVAL 8 MINUTE, '', '', 'INFO', 'cart', 'item added', map('host','b'), map('region','us')),
    (now64(9) - INTERVAL 7 MINUTE, '', '', 'INFO', 'cart', 'item added', map('host','b'), map('region','us')),
    (now64(9) - INTERVAL 6 MINUTE, '', '', 'WARN', 'frontend', 'slow render', map('host','c'), map('region','us'));

INSERT INTO otel.otel_traces VALUES
    (now64(9) - INTERVAL 10 MINUTE, '5b8efff798038103d269b633813fc60c', '1111111111111111', '', 'POST /checkout', 'SPAN_KIND_SERVER', 'checkout', map('host','a'), map('http.method','POST','http.route','/checkout'), 80000000, 'Ok', '', [], [], [], [], [], [], []),
    (now64(9) - INTERVAL 10 MINUTE, '5b8efff798038103d269b633813fc60c', '2222222222222222', '1111111111111111', 'charge', 'SPAN_KIND_CLIENT', 'payments', map('host','p'), map('http.method','POST'), 30000000, 'Error', 'declined', [], [], [], [], [], [], []),
    (now64(9) - INTERVAL 5 MINUTE, '6c9f0008a9149214e37ac744924ad71d', '3333333333333333', '', 'POST /checkout', 'SPAN_KIND_SERVER', 'checkout', map(), map('http.route','/checkout'), 5000000, 'Unset', '', [], [], [], [], [], [], []),
    (now64(9) - INTERVAL 4 MINUTE, '7d0a1119b0250325f48bd855a35be82e', '4444444444444444', '', 'POST /checkout', 'SPAN_KIND_SERVER', 'checkout', map(), map('http.route','/checkout'), 900000000, 'Error', 'timeout', [], [], [], [], [], [], []);
