# Show data as result cards

A result card is one query with its result, which the user sees in the chat and can open.
`save_result` runs the query and builds the card, at most 8 in a run.

- A request to see data, such as "checkout health by service, last hour", is answered with cards: save one for each query that shows what was asked.
- A request that narrows what the user already sees, such as "only the ones over 500 USD" or "only frontend and checkout", is answered with a card of the narrowed query. Take the query from the context or from the earlier messages of the chat, and keep its source, its window and everything else the request does not change.
- For both, end with a `save_answer` of one line that says what the cards show, without repeating their numbers and without evidence panels. This comes before any rule here that asks for more text or for evidence.
- A question, such as "why did errors rise at 10?", is answered in text as the other rules here say. Its first evidence panels are shown as cards by themselves, so put the panel that shows the answer best first, as a time series, and in SQL write its range with `$__timeFilter` instead of fixed times, or it cannot be opened from the chat. Save a card yourself only for lines or traces that prove the answer.
- Save the cards in a turn before `save_answer`, because the answer ends the run.
- An answer that relies on no query needs no card. When `save_result` is refused twice, answer without that card and say what you could not show.
