package codegraph

// Edge resolution origins and their fixed confidence values. This is the single
// table the code graph uses (OKF-N3GWW3KZRC56 REQ-102, REQ-103); origins are
// listed in descending confidence. Values are fixed and explainable rather
// than learned, following the *_constants.go convention of changerisk and
// codehealth.
const (
	// OriginLocalScope: the name is bound in the referencing scope (REQ-201).
	OriginLocalScope = "local_scope"
	// OriginImportResolved: the name (or its receiver) is bound by an import
	// that resolves to the target's file, or names the external package
	// (REQ-202, REQ-210).
	OriginImportResolved = "import_resolved"
	// OriginReceiverTyped: the call's receiver type owns the target method
	// (REQ-205).
	OriginReceiverTyped = "receiver_typed"
	// OriginSameFile: the only matching definition in the referencing file
	// (REQ-206).
	OriginSameFile = "same_file"
	// OriginSamePackage: the only matching definition in the referencing
	// file's directory (REQ-207).
	OriginSamePackage = "same_package"
	// OriginNameUnique: the only matching definition in the repository
	// (REQ-208).
	OriginNameUnique = "name_unique"
	// OriginNameAmbiguous: one of several matching definitions, none selected
	// by a stronger origin (REQ-203, REQ-204).
	OriginNameAmbiguous = "name_ambiguous"
)

// Confidence values, one per origin.
const (
	ConfidenceLocalScope     = 0.95
	ConfidenceImportResolved = 0.90
	ConfidenceReceiverTyped  = 0.85
	ConfidenceSameFile       = 0.75
	ConfidenceSamePackage    = 0.65
	ConfidenceNameUnique     = 0.55
	ConfidenceNameAmbiguous  = 0.30
)

// DefaultMinConfidence is the traversal floor applied when a consumer supplies
// none. It admits every origin except name_ambiguous (REQ-303).
const DefaultMinConfidence = 0.50

// Edge kinds (REQ-104).
const (
	KindCalls      = "calls"
	KindReferences = "references"
	KindImports    = "imports"
	KindExtends    = "extends"
	KindImplements = "implements"
	KindTypeUse    = "type_use"
)

// Origins lists every origin in descending confidence order.
var Origins = []string{
	OriginLocalScope, OriginImportResolved, OriginReceiverTyped,
	OriginSameFile, OriginSamePackage, OriginNameUnique, OriginNameAmbiguous,
}

var originConfidence = map[string]float64{
	OriginLocalScope:     ConfidenceLocalScope,
	OriginImportResolved: ConfidenceImportResolved,
	OriginReceiverTyped:  ConfidenceReceiverTyped,
	OriginSameFile:       ConfidenceSameFile,
	OriginSamePackage:    ConfidenceSamePackage,
	OriginNameUnique:     ConfidenceNameUnique,
	OriginNameAmbiguous:  ConfidenceNameAmbiguous,
}

// Confidence returns the fixed confidence of origin (0 when unknown).
func Confidence(origin string) float64 { return originConfidence[origin] }

// edgeKind classifies a reference from its tags capture kind and the grammar
// field its name occupies.
func edgeKind(tagKind, field string) string {
	switch tagKind {
	case "call", "macro":
		return KindCalls
	case "class", "type":
		return KindTypeUse
	case "extends", "inherits", "superclass":
		return KindExtends
	case "implements", "implementation":
		if field == "type" { // Rust `impl Type { ... }` names the type, not a trait
			return KindReferences
		}
		return KindImplements
	case "import", "include":
		return KindImports
	}
	return KindReferences
}

// kindRank orders edge kinds for a deterministic choice when one target is
// referenced with several kinds at equal origin strength.
var kindRank = map[string]int{
	KindCalls: 0, KindExtends: 1, KindImplements: 2, KindTypeUse: 3, KindImports: 4, KindReferences: 5,
}
