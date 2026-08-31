package changerisk

// These policy parameters are a Pyra-owned deterministic heuristic over the
// publicly described just-in-time change metrics represented by ChangeFeatures.
// They are not trained parameters and are not copied from another product.
// Log transforms keep large diffs from dominating without bound; zero means and
// unit scales make every contribution directly auditable as weight × value.

type modelConstants struct {
	Features  []string
	Log1p     []bool
	Mean      []float64
	Std       []float64
	Coef      []float64
	Intercept float64
}

var defaultConstants = modelConstants{
	Features:  []string{"la", "ld", "nf", "nd", "ns", "entropy", "exp"},
	Log1p:     []bool{true, true, true, true, true, false, true},
	Mean:      []float64{0, 0, 0, 0, 0, 0, 0},
	Std:       []float64{1, 1, 1, 1, 1, 1, 1},
	Coef:      []float64{0.55, 0.25, 0.70, 0.30, 0.25, 0.20, -0.15},
	Intercept: -3.0,
}
