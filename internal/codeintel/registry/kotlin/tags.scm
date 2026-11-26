; Definition and reference tags for Kotlin. Authored for Pyra from the
; tree-sitter-kotlin grammar's node types (class_declaration,
; object_declaration, function_declaration, call_expression,
; navigation_expression, delegation_specifier, user_type); no Repowise or
; third-party query file was copied. The grammar declares no field names, so
; patterns match child node kinds.

(class_declaration (type_identifier) @name) @definition.class
(object_declaration (type_identifier) @name) @definition.class
(type_alias (type_identifier) @name) @definition.type

; Methods (in a class or object body) before free functions.
(class_body (function_declaration (simple_identifier) @name) @definition.method)
(function_declaration (simple_identifier) @name) @definition.function

; Calls: f(), recv.f()
(call_expression . (simple_identifier) @name) @reference.call
(call_expression
  (navigation_expression (navigation_suffix (simple_identifier) @name))) @reference.call

; Supertypes: class A : Base(), Named
(delegation_specifier (constructor_invocation (user_type (type_identifier) @name))) @reference.extends
(delegation_specifier (user_type (type_identifier) @name)) @reference.implements

; Type uses.
(user_type (type_identifier) @name @reference.type)
