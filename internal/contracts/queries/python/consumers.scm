; HTTP client calls for Python requests and httpx (module functions and
; Session/Client instances). Authored for Pyra from the tree-sitter-python
; grammar's node types and the libraries' documentation; no Repowise or
; third-party query file was copied.
(call
  function: (attribute object: (identifier) @recv attribute: (identifier) @method)
  arguments: (argument_list) @args) @call
