## What changed

<!-- Describe the change and why it is needed. Link the issue it closes. -->

## How you checked it

<!-- The commands you ran, such as `make ci`, and anything you tried by hand. -->

## Who reviewed it

<!-- The person or agent session that read the diff and did not write it, and what it found. -->

## Checklist

- [ ] `make ci` passes.
- [ ] Every commit is signed off (`git commit -s`).
- [ ] New behavior has a unit test.
- [ ] Generated files are committed with their sources (`make generate`, `make golden`).
- [ ] A changed setting name, API or CLI flag says above what stops working and what to use instead.
- [ ] A user-visible change names the docs page to update and what it should say.
- [ ] Each commit is one complete change, and its message describes the change only.
- [ ] A dependency added, removed or updated has its reason in `dependencies.yaml`, and an update links the upstream commits it brings in.
