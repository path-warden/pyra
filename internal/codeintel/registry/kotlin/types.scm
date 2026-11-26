; Receiver-type bindings for Kotlin. Authored for Pyra from the
; tree-sitter-kotlin grammar's node types; no third-party query file was
; copied.

; Locals and top-level properties: val p: Point = ... / val r = Repo()
(statements (property_declaration (variable_declaration (simple_identifier) @type.var (user_type (type_identifier) @type.name))))
(statements (property_declaration (variable_declaration (simple_identifier) @type.var) (call_expression . (simple_identifier) @type.call)))
(source_file (property_declaration (variable_declaration (simple_identifier) @type.var (user_type (type_identifier) @type.name))))
(source_file (property_declaration (variable_declaration (simple_identifier) @type.var) (call_expression . (simple_identifier) @type.call)))

; fun f(r: Repo)
(parameter (simple_identifier) @type.var (user_type (type_identifier) @type.name))

; class Svc(private val repo: Repo)
(class_parameter (binding_pattern_kind) (simple_identifier) @type.field (user_type (type_identifier) @type.name))

; Class properties: val cache: Cache / val cache = Cache()
(class_body (property_declaration (variable_declaration (simple_identifier) @type.field (user_type (type_identifier) @type.name))))
(class_body (property_declaration (variable_declaration (simple_identifier) @type.field) (call_expression . (simple_identifier) @type.call)))

; fun make(): Repo
(function_declaration (simple_identifier) @returns.name (user_type (type_identifier) @returns.type))

; Extension functions are owned by their receiver type: fun Repo.x()
(function_declaration
  (receiver_type (user_type (type_identifier) @owner.type))
  (simple_identifier) @owner.name)
