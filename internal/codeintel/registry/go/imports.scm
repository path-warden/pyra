; Import bindings for Go. Authored for Pyra from the tree-sitter-go grammar's
; node types (import_spec: name, path); no third-party query file was copied.

; import alias "path"
(import_spec
  name: (package_identifier) @import.namespace
  path: (interpreted_string_literal) @import.module)

; import . "path"
(import_spec
  name: (dot)
  path: (interpreted_string_literal) @import.wildcard)

; import "path" (binds the package name)
(import_spec
  !name
  path: (interpreted_string_literal) @import.module)
