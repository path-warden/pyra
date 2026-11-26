; Receiver-type bindings for Java. Authored for Pyra from the tree-sitter-java
; grammar's node types; no third-party query file was copied.

; Repo r = ...;  (generic: the raw type)
(local_variable_declaration
  type: [(type_identifier) @type.name (generic_type (type_identifier) @type.name) (scoped_type_identifier (type_identifier) @type.name)]
  declarator: (variable_declarator name: (identifier) @type.var))

; var r = new Repo();
(local_variable_declaration
  declarator: (variable_declarator
    name: (identifier) @type.var
    value: (object_creation_expression type: [(type_identifier) @type.name (generic_type (type_identifier) @type.name)])))

; void f(Repo r)
(formal_parameter
  type: [(type_identifier) @type.name (generic_type (type_identifier) @type.name)]
  name: (identifier) @type.var)

; private Repo repo;
(field_declaration
  type: [(type_identifier) @type.name (generic_type (type_identifier) @type.name)]
  declarator: (variable_declarator name: (identifier) @type.field))

; Repo make() { ... }
(method_declaration
  type: (type_identifier) @returns.type
  name: (identifier) @returns.name)
