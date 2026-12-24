# Investigate with Observebase

You do this investigation yourself, with your own model and the Observebase tools you have; nothing is queued on the server.
Work through these steps in order, and say in one line when you move to the next.

## 1. Fix the question

State what changed, on which service or dashboard, and in which window.
When the user gave no window, start with the last hour and widen it only when the change began earlier.
Look for an earlier answer with list_observations and search_workspace, and read it with get_observation before you go on.

## 2. See it in the data

Find the datasources with list_datasources and the services with list_services.
Show that the change is real with query_range, and note when it began and how large it is.
When it is not there, say so, say what you checked, and stop.

## 3. List what could cause it

Write down at least two causes that would explain what you see, and for each the reading that would rule it out.
Look beside the signal for what changed at that time: list_annotations for deploys and other markers, and list_activity for changes in the workspace.

## 4. Tell the causes apart

Read the data that separates the causes, not more data that fits the first one.
For errors, rank the services by error counts before you read one trace: trace_error_origins counts failing requests at the span where each failure starts.
For slow requests, trace_slow_path finds where the time goes.
For logs, log_patterns groups the lines and log_facets counts their fields.
A query that returns nothing matched nothing: check the values it filters on before you read it as zero.
Mark each cause as supported, ruled out or still open, with the reading that decided it.

## 5. Answer

Start with one sentence: the cause, or that you did not find one.
Then give the evidence, each figure with its query's window, and the causes you ruled out.
Call a cause likely, not certain, when nothing ruled out the others.

## 6. Keep it

Ask the user before you save, unless they already asked for it.
Then file the answer with create_observation, in a folder from list_folders, and add the panels that show the evidence with add_block.
