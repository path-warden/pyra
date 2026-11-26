; Receiver-type bindings for Go. Authored for Pyra from the tree-sitter-go
; grammar's node types; no third-party query file was copied.

; Parameters, including method receivers: (s *Server), (t *testing.T)
(parameter_declaration
  name: (identifier) @type.var
  type: [
    (type_identifier) @type.name
    (pointer_type (type_identifier) @type.name)
  ])
(parameter_declaration
  name: (identifier) @type.var
  type: [
    (qualified_type package: (package_identifier) @type.qualifier name: (type_identifier) @type.name)
    (pointer_type (qualified_type package: (package_identifier) @type.qualifier name: (type_identifier) @type.name))
  ])

; var c Cache / var c cache.Cache
(var_spec
  name: (identifier) @type.var
  type: [
    (type_identifier) @type.name
    (pointer_type (type_identifier) @type.name)
  ])
(var_spec
  name: (identifier) @type.var
  type: [
    (qualified_type package: (package_identifier) @type.qualifier name: (type_identifier) @type.name)
    (pointer_type (qualified_type package: (package_identifier) @type.qualifier name: (type_identifier) @type.name))
  ])

; x := Store{} / x := &Store{} / x := pkg.Store{}
(short_var_declaration
  left: (expression_list . (identifier) @type.var)
  right: (expression_list . [
    (composite_literal type: (type_identifier) @type.name)
    (unary_expression operand: (composite_literal type: (type_identifier) @type.name))
  ]))
(short_var_declaration
  left: (expression_list . (identifier) @type.var)
  right: (expression_list . [
    (composite_literal type: (qualified_type package: (package_identifier) @type.qualifier name: (type_identifier) @type.name))
    (unary_expression operand: (composite_literal type: (qualified_type package: (package_identifier) @type.qualifier name: (type_identifier) @type.name)))
  ]))

; x, err := New() — each variable holds the result at its position
(short_var_declaration
  left: (expression_list (identifier) @type.var)
  right: (expression_list . (call_expression function: (identifier) @type.call) .))
(short_var_declaration
  left: (expression_list (identifier) @type.var)
  right: (expression_list . (call_expression
    function: (selector_expression operand: (identifier) @type.qualifier field: (field_identifier) @type.call)) .))

; var x = New() / var x = pkg.New()
(var_spec
  name: (identifier) @type.var
  value: (expression_list . (call_expression function: (identifier) @type.call)))
(var_spec
  name: (identifier) @type.var
  value: (expression_list . (call_expression
    function: (selector_expression operand: (identifier) @type.qualifier field: (field_identifier) @type.call))))

; func New() *Store / func New() (Store, error) / func Open() (*os.File, error)
(function_declaration
  name: (identifier) @returns.name
  result: [
    (type_identifier) @returns.type
    (pointer_type (type_identifier) @returns.type)
  ])
(function_declaration
  name: (identifier) @returns.name
  result: [
    (qualified_type package: (package_identifier) @returns.qualifier name: (type_identifier) @returns.type)
    (pointer_type (qualified_type package: (package_identifier) @returns.qualifier name: (type_identifier) @returns.type))
  ])
(function_declaration
  name: (identifier) @returns.name
  result: (parameter_list (parameter_declaration type: [
    (type_identifier) @returns.type
    (pointer_type (type_identifier) @returns.type)
  ])))
(function_declaration
  name: (identifier) @returns.name
  result: (parameter_list (parameter_declaration type: [
    (qualified_type package: (package_identifier) @returns.qualifier name: (type_identifier) @returns.type)
    (pointer_type (qualified_type package: (package_identifier) @returns.qualifier name: (type_identifier) @returns.type))
  ])))

; Methods are owned by their receiver type.
(method_declaration
  receiver: (parameter_list (parameter_declaration type: [
    (type_identifier) @owner.type
    (pointer_type (type_identifier) @owner.type)
  ]))
  name: (field_identifier) @owner.name)

; Struct fields: type Server struct { store *Store; clock *time.Clock }
(field_declaration
  name: (field_identifier) @type.field
  type: [
    (type_identifier) @type.name
    (pointer_type (type_identifier) @type.name)
  ])
(field_declaration
  name: (field_identifier) @type.field
  type: [
    (qualified_type package: (package_identifier) @type.qualifier name: (type_identifier) @type.name)
    (pointer_type (qualified_type package: (package_identifier) @type.qualifier name: (type_identifier) @type.name))
  ])

; Method results: func (s *Server) Store() *Store
(method_declaration
  name: (field_identifier) @returns.name
  result: [
    (type_identifier) @returns.type
    (pointer_type (type_identifier) @returns.type)
  ])
(method_declaration
  name: (field_identifier) @returns.name
  result: [
    (qualified_type package: (package_identifier) @returns.qualifier name: (type_identifier) @returns.type)
    (pointer_type (qualified_type package: (package_identifier) @returns.qualifier name: (type_identifier) @returns.type))
  ])
(method_declaration
  name: (field_identifier) @returns.name
  result: (parameter_list (parameter_declaration type: [
    (type_identifier) @returns.type
    (pointer_type (type_identifier) @returns.type)
  ])))
(method_declaration
  name: (field_identifier) @returns.name
  result: (parameter_list (parameter_declaration type: [
    (qualified_type package: (package_identifier) @returns.qualifier name: (type_identifier) @returns.type)
    (pointer_type (qualified_type package: (package_identifier) @returns.qualifier name: (type_identifier) @returns.type))
  ])))
