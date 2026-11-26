; Route registrations for Go net/http, chi, gin, and echo: method calls on a
; router or on the http package. Authored for Pyra from the tree-sitter-go
; grammar's node types and the frameworks' documentation; no Repowise or
; third-party query file was copied.
(call_expression
  function: (selector_expression operand: (_) @recv field: (field_identifier) @method)
  arguments: (argument_list) @args) @call
