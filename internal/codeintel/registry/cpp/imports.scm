; Include directives for C++. Authored for Pyra from the tree-sitter-cpp grammar's
; node types (preproc_include: path); no third-party query file was copied.

; #include "header.h"
(preproc_include path: (string_literal) @import.module)

; #include <header.h>
(preproc_include path: (system_lib_string) @import.system)
