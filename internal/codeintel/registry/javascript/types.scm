; Receiver-type bindings for JavaScript. Authored for Pyra from the
; tree-sitter-javascript grammar's node types; no third-party query file was
; copied.

; const c = new Calc()
(variable_declarator
  name: (identifier) @type.var
  value: (new_expression constructor: [(identifier) @type.name (member_expression property: (property_identifier) @type.name)]))

; const c = makeCalc()
(variable_declarator
  name: (identifier) @type.var
  value: (call_expression function: [(identifier) @type.call (member_expression property: (property_identifier) @type.call)]))

; this.repo = new Repo()
(assignment_expression
  left: (member_expression object: (this) property: (property_identifier) @type.field)
  right: (new_expression constructor: [(identifier) @type.name (member_expression property: (property_identifier) @type.name)]))
