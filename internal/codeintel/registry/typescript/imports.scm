; Import bindings and re-exports for TypeScript. Authored for Pyra from the
; tree-sitter-typescript grammar's node types; no third-party query file was
; copied.

; import { NAME } from "MODULE"
(import_statement
  (import_clause
    (named_imports
      (import_specifier name: (identifier) @import.name !alias)))
  source: (string (string_fragment) @import.module))

; import { NAME as ALIAS } from "MODULE"
(import_statement
  (import_clause
    (named_imports
      (import_specifier
        name: (identifier) @import.source
        alias: (identifier) @import.name)))
  source: (string (string_fragment) @import.module))

; import * as NS from "MODULE"
(import_statement
  (import_clause (namespace_import (identifier) @import.namespace))
  source: (string (string_fragment) @import.module))

; import DEFAULT from "MODULE"
(import_statement
  (import_clause (identifier) @import.default)
  source: (string (string_fragment) @import.module))

; export { NAME } from "MODULE" / export { SOURCE as NAME } from "MODULE"
(export_statement
  (export_clause (export_specifier name: (identifier) @reexport.name !alias))
  source: (string (string_fragment) @reexport.module))
(export_statement
  (export_clause (export_specifier name: (identifier) @reexport.source alias: (identifier) @reexport.name))
  source: (string (string_fragment) @reexport.module))

; export * from "MODULE"
(export_statement
  "*"
  source: (string (string_fragment) @reexport.module)) @reexport.all
