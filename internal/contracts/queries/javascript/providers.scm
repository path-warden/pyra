; Route registrations for Express (app.get, router.post, app.route().get,
; app.use mounts). NestJS decorators are read from class bodies in Go.
; Authored for Pyra from the tree-sitter-javascript grammar's node types and
; the frameworks' documentation; no Repowise or third-party query file was
; copied.
(call_expression
  function: (member_expression object: (_) @recv property: (property_identifier) @method)
  arguments: (arguments) @args) @call
