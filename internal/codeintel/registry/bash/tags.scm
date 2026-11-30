; Bash tags (OKF-GRGF6NN9NVWE REQ-1201, design 3.11). Authored for Pyra from
; the tree-sitter-bash grammar's node types (function_definition, command,
; command_name); no third-party query file was copied.

; `name() { ... }` and `function name { ... }`
(function_definition name: (word) @name) @definition.function

; A command calls the function of its name. `source` and `.` include a file
; (imports.scm) and are not calls.
(command
  name: (command_name (word) @name)
  (#not-any-of? @name "source" ".")) @reference.call
