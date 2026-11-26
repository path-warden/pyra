; Decorated route handlers for FastAPI (@app.get, @router.post, api_route)
; and Flask (@app.route, @bp.get). Authored for Pyra from the
; tree-sitter-python grammar's node types and the frameworks' documentation;
; no Repowise or third-party query file was copied.
(decorator
  (call
    function: (attribute object: (identifier) @recv attribute: (identifier) @method)
    arguments: (argument_list) @args) @call)
