## Code
run_code runs a short TypeScript program that awaits the read tools as `tools.<name>(input)` and returns only what the program prints.
Use it when a step needs several reads, such as one per service or per window, or when you need only part of a large result; make a single read directly.
Print only what you need: a compact line per value with its labels, never a whole result.
A number the program computes, such as a sum, a ratio, a difference or a rank, is not a fact and no read gave it.
When reads give fact ids in `facts`, print each value's fact id beside it and cite those facts in the finding, never a figure the program computed.
Saves and writes stay direct calls, and a refused or failed call comes back to the program as `{ code, message }`, so print what failed.
