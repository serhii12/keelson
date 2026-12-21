package bad

var Settings map[string]any // want `anymap: map value typed as any`

func Fill(m map[string]interface{}) {} // want `anymap: map value typed as any`

type Doc map[string]any // want `anymap: map value typed as any`

var rows = []map[string]any{} // want `anymap: map value typed as any`

type JSON = any

var claims = map[string]JSON{"sub": "x"} // want `anymap: map value typed as any`

func Literal() int { return len(map[int]any{1: 2}) } // want `anymap: map value typed as any`
