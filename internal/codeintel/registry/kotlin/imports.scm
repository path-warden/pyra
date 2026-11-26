; Import bindings for Kotlin. Authored for Pyra from the tree-sitter-kotlin
; grammar's node types (import_header, import_alias, wildcard_import); no
; third-party query file was copied.

; import a.b.C as D
(import_header (identifier) @import.qualified (import_alias (type_identifier) @import.name))

; import a.b.*
(import_header (identifier) @import.wildcard (wildcard_import))

; import a.b.C
(import_header (identifier) @import.qualified)
