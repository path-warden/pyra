; HTTP client calls for fetch and axios (axios.get, axios(config), instances
; from axios.create). Authored for Pyra from the tree-sitter-typescript
; grammar's node types and the libraries' documentation; no Repowise or
; third-party query file was copied.
(call_expression
  function: (_) @function
  arguments: (arguments) @args) @call
