; Receiver-type bindings for Rust. Authored for Pyra from the tree-sitter-rust
; grammar's node types; no third-party query file was copied.

; let s: Server = ...;
(let_declaration
  pattern: (identifier) @type.var
  type: [
    (type_identifier) @type.name
    (reference_type type: (type_identifier) @type.name)
    (generic_type type: (type_identifier) @type.name)
    (scoped_type_identifier name: (type_identifier) @type.name)
  ])

; let s = Server::new();  (an associated constructor)
(let_declaration
  pattern: (identifier) @type.var
  value: (call_expression function: (scoped_identifier path: (identifier) @type.name)))

; let s = Server { .. };
(let_declaration
  pattern: (identifier) @type.var
  value: (struct_expression name: (type_identifier) @type.name))

; let s = make();
(let_declaration
  pattern: (identifier) @type.var
  value: (call_expression function: (identifier) @type.call))

; fn f(s: &Server)
(parameter
  pattern: (identifier) @type.var
  type: [(type_identifier) @type.name (reference_type type: (type_identifier) @type.name)])

; struct App { srv: Server }
(field_declaration
  name: (field_identifier) @type.field
  type: [(type_identifier) @type.name (reference_type type: (type_identifier) @type.name)])

; fn make() -> Server
(function_item
  name: (identifier) @returns.name
  return_type: (type_identifier) @returns.type)
