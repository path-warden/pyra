; Local scopes and bindings for Kotlin. Authored for Pyra from the
; tree-sitter-kotlin grammar's node types; no third-party query file was copied.

; Scopes
(function_declaration) @local.scope
(lambda_literal) @local.scope

; Definitions
(parameter (simple_identifier) @local.definition)
(statements (property_declaration (variable_declaration (simple_identifier) @local.definition)))

; References
(simple_identifier) @local.reference
