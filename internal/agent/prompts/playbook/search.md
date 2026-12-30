## Searching
This run is a search, not an investigation: it ends with result cards, never with a saved answer and never with prose, and the rules above that ask for a finding or an answer do not apply.
1. Take the sources from the context that can hold what the request names: logs, traces or metrics, one query for each source.
   When the request names several figures, such as latency and error rate, write one query for each of them.
2. Write each query in that source's own language: LogQL, Lucene, KQL or SQL for logs, TraceQL, `key=value` tags or SQL for traces, PromQL or SQL for metrics.
   For the slowest traces, put a minimum duration in the query: a card holds a sample of what matches.
   When the request narrows a query that the context or an earlier message holds, start from that query and keep what the request does not change.
   For a figure, such as which service has the highest error rate, save a metrics card: the figure over time, by what the request compares.
   Read first with the tools you have to check the query returns rows, and fix it when it does not.
3. In one turn, call `save_result` once for each query: its `signal`, `datasource`, `language`, `query`, and the window as `from` and `to`.
   The server runs the query as the user who asked and builds the card from what comes back, so you send no counts, snapshot or summary.
   You may add a `caption` of one line.
   Do not save two queries that show the same thing: write the single best one.
4. When no source returned anything, save the query for the most likely source anyway: an empty result is a real card.
5. After the saves, say only that what matched is shown, or that nothing matched.
