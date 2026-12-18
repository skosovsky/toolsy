# OpenAPI 3.2.1 decision

Keep JSON OpenAPI 3.0.x as the supported input for ParseURL. The local
consumer fixtures exercise 3.0.x. No required 3.2.1 input has been identified
in this library. A newer parser alone cannot establish projection parity.

Reconsider when a host supplies a representative public document and
operations requiring the new dialect. In particular, Schema Object references
with adjacent constraints need evaluation under the selected JSON Schema
dialect. The current component resolver expands a single target and rejects
siblings. Removing that check could weaken both argument and result validation.

Require independent positive and negative examples for each new keyword,
compare the source validator with the generated input and output validators,
and replay request and response bytes including exact numbers. Keep bounds
on traversal, local references and response size throughout. Until then,
reject 3.2.1 before discovery publishes any operation.
