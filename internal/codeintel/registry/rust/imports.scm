; Import bindings for Rust. Authored for Pyra from the tree-sitter-rust
; grammar's node types; no third-party query file was copied.

; use a::b::c;  use c;
(use_declaration argument: (scoped_identifier) @import.qualified)
(use_declaration argument: (identifier) @import.qualified)

; use a::b::c as d;
(use_declaration
  argument: (use_as_clause path: (_) @import.qualified alias: (identifier) @import.name))

; use a::b::{c, d as e};
(use_declaration
  argument: (scoped_use_list
    path: (_) @import.module
    list: (use_list (identifier) @import.name)))
(use_declaration
  argument: (scoped_use_list
    path: (_) @import.module
    list: (use_list (use_as_clause path: (identifier) @import.source alias: (identifier) @import.name))))

; use a::b::*;
(use_declaration argument: (use_wildcard (_) @import.wildcard))

; mod util;
(mod_item name: (identifier) @import.mod !body)
