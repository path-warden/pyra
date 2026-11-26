; HTTP client calls for Go net/http (http.Get/Post/Head/PostForm,
; http.NewRequest[WithContext]). Authored for Pyra from the tree-sitter-go
; grammar's node types and the net/http documentation; no Repowise or
; third-party query file was copied.
(call_expression
  function: (selector_expression operand: (identifier) @recv field: (field_identifier) @method)
  arguments: (argument_list) @args) @call
