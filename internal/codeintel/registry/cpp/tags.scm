; Definition and reference tags for C++. Authored for Pyra from the
; tree-sitter-cpp grammar's node types (function_definition,
; function_declarator, qualified_identifier, class_specifier,
; base_class_clause, new_expression, call_expression); no Repowise or
; third-party query file was copied.

; Methods defined in a class body.
(field_declaration_list
  (function_definition
    declarator: (function_declarator declarator: [(field_identifier) (identifier)] @name)) @definition.method)
(field_declaration_list
  (template_declaration
    (function_definition
      declarator: (function_declarator declarator: [(field_identifier) (identifier)] @name)) @definition.method))

; Out-of-line methods: void Server::start() { }
(function_definition
  declarator: (function_declarator declarator: (qualified_identifier name: (identifier) @name))) @definition.method

; Free functions.
(function_definition
  declarator: (function_declarator declarator: (identifier) @name)) @definition.function
(function_definition
  declarator: (pointer_declarator declarator: (function_declarator declarator: (identifier) @name))) @definition.function
(function_definition
  declarator: (reference_declarator (function_declarator declarator: (identifier) @name))) @definition.function

(class_specifier name: (type_identifier) @name body: (_)) @definition.class
(struct_specifier name: (type_identifier) @name body: (_)) @definition.class
(union_specifier name: (type_identifier) @name body: (_)) @definition.class
(enum_specifier name: (type_identifier) @name body: (_)) @definition.type
(type_definition declarator: (type_identifier) @name) @definition.type
(alias_declaration name: (type_identifier) @name) @definition.type

(preproc_function_def name: (identifier) @name) @definition.macro

; Calls: f(), obj.f(), ptr->f(), ns::f(), Type::f()
(call_expression function: (identifier) @name) @reference.call
(call_expression function: (field_expression field: (field_identifier) @name)) @reference.call
(call_expression function: (qualified_identifier name: (identifier) @name)) @reference.call

; new Type(...)
(new_expression type: (type_identifier) @name) @reference.class

; class Server : public Base
(base_class_clause (type_identifier) @name @reference.extends)

; Type uses in declarations.
(declaration type: (type_identifier) @name @reference.type)
(parameter_declaration type: (type_identifier) @name @reference.type)
(field_declaration type: (type_identifier) @name @reference.type)
