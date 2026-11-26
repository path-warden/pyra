; Receiver-type bindings for C++. Authored for Pyra from the tree-sitter-cpp
; grammar's node types; no third-party query file was copied.

; Server s; Server s{}; Server* p = ...; Server* p;
(declaration type: (type_identifier) @type.name declarator: (identifier) @type.var)
(declaration type: (type_identifier) @type.name declarator: (init_declarator declarator: (identifier) @type.var))
(declaration type: (type_identifier) @type.name declarator: (init_declarator declarator: (pointer_declarator declarator: (identifier) @type.var)))
(declaration type: (type_identifier) @type.name declarator: (pointer_declarator declarator: (identifier) @type.var))

; auto p = new Server(); auto s = Server(); auto s = make();
(declaration
  type: (placeholder_type_specifier)
  declarator: (init_declarator declarator: (identifier) @type.var value: (new_expression type: (type_identifier) @type.name)))
(declaration
  type: (placeholder_type_specifier)
  declarator: (init_declarator declarator: (identifier) @type.var value: (call_expression function: (identifier) @type.call)))

; void f(Server s) / (Server* s)
(parameter_declaration
  type: (type_identifier) @type.name
  declarator: [(identifier) @type.var (pointer_declarator declarator: (identifier) @type.var)])

; class members: Store* store_;
(field_declaration
  type: (type_identifier) @type.name
  declarator: [(field_identifier) @type.field (pointer_declarator declarator: (field_identifier) @type.field)])

; Server make() { }
(function_definition
  type: (type_identifier) @returns.type
  declarator: (function_declarator declarator: [(identifier) (field_identifier)] @returns.name))

; Out-of-line methods are owned by their qualifying type.
(function_definition
  declarator: (function_declarator
    declarator: (qualified_identifier scope: (_) @owner.type name: (identifier) @owner.name)))
