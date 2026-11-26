; Local scopes and bindings for C. Authored for Pyra from the tree-sitter-c
; grammar's node types; no third-party query file was copied.

; Scopes
(function_definition) @local.scope
(compound_statement) @local.scope

; Definitions
(parameter_declaration declarator: (identifier) @local.definition)
(parameter_declaration declarator: (pointer_declarator declarator: (identifier) @local.definition))
(declaration declarator: (identifier) @local.definition)
(declaration declarator: (init_declarator declarator: (identifier) @local.definition))

; References
(identifier) @local.reference
