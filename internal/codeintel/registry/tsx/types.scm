; Receiver-type bindings for TypeScript. Authored for Pyra from the
; tree-sitter-typescript grammar's node types; no third-party query file was
; copied.

; const c = new Calc()
(variable_declarator
  name: (identifier) @type.var
  value: (new_expression constructor: [(identifier) @type.name (member_expression property: (property_identifier) @type.name)]))

; const c = makeCalc()
(variable_declarator
  name: (identifier) @type.var
  value: (call_expression function: [(identifier) @type.call (member_expression property: (property_identifier) @type.call)]))

; const c: Calc = ...
(variable_declarator
  name: (identifier) @type.var
  type: (type_annotation [(type_identifier) @type.name (generic_type name: (type_identifier) @type.name)]))

; (u: User) / (u?: User)
(required_parameter
  pattern: (identifier) @type.var
  type: (type_annotation (type_identifier) @type.name))
(optional_parameter
  pattern: (identifier) @type.var
  type: (type_annotation (type_identifier) @type.name))

; constructor(private repo: Repo) — a parameter property is a member
(required_parameter
  (accessibility_modifier)
  pattern: (identifier) @type.field
  type: (type_annotation (type_identifier) @type.name))

; class fields: repo: Repo / repo = new Repo()
(public_field_definition
  name: (property_identifier) @type.field
  type: (type_annotation (type_identifier) @type.name))
(public_field_definition
  name: (property_identifier) @type.field
  value: (new_expression constructor: (identifier) @type.name))

; this.repo = new Repo()
(assignment_expression
  left: (member_expression object: (this) property: (property_identifier) @type.field)
  right: (new_expression constructor: (identifier) @type.name))

; function make(): Calc / make(): Calc { }
(function_declaration
  name: (identifier) @returns.name
  return_type: (type_annotation (type_identifier) @returns.type))
(method_definition
  name: (property_identifier) @returns.name
  return_type: (type_annotation (type_identifier) @returns.type))
