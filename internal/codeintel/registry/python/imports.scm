; Import bindings for Python. Authored for Pyra from the tree-sitter-python
; grammar's node types; no third-party query file was copied.

; from MODULE import NAME
(import_from_statement
  module_name: (_) @import.module
  name: (dotted_name (identifier) @import.name))

; from MODULE import NAME as ALIAS
(import_from_statement
  module_name: (_) @import.module
  (aliased_import
    name: (dotted_name (identifier) @import.source)
    alias: (identifier) @import.name))

; from MODULE import *
(import_from_statement
  module_name: (_) @import.wildcard
  (wildcard_import))

; import a.b (binds the dotted module)
(import_statement
  name: (dotted_name) @import.module)

; import a.b as c
(import_statement
  name: (aliased_import
    name: (dotted_name) @import.module
    alias: (identifier) @import.namespace))
