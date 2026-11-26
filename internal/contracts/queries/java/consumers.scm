; Spring RestTemplate (getForObject, postForEntity, exchange, ...) and
; WebClient (get().uri(...)) calls. Authored for Pyra from the tree-sitter-java
; grammar's node types and the Spring documentation; no Repowise or
; third-party query file was copied.
(method_invocation
  name: (identifier) @method
  arguments: (argument_list) @args) @call
