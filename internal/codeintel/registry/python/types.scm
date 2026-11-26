; Receiver-type bindings for Python. Authored for Pyra from the
; tree-sitter-python grammar's node types; no third-party query file was copied.

; x = User() / x = mod.User()
(assignment
  left: (identifier) @type.var
  right: (call function: [(identifier) @type.call (attribute attribute: (identifier) @type.call)]))

; x: User = ...
(assignment
  left: (identifier) @type.var
  type: (type) @type.name)

; def f(u: User) / def f(u: User = None)
(typed_parameter (identifier) @type.var type: (type) @type.name)
(typed_default_parameter name: (identifier) @type.var type: (type) @type.name)

; self.repo = Repo() / self.repo = repo
(assignment
  left: (attribute object: (identifier) attribute: (identifier) @type.field)
  right: (call function: [(identifier) @type.call (attribute attribute: (identifier) @type.call)]))
(assignment
  left: (attribute object: (identifier) attribute: (identifier) @type.field)
  right: (identifier) @type.alias)

; def make() -> User
(function_definition
  name: (identifier) @returns.name
  return_type: (type) @returns.type)
