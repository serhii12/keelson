package bad

func Save(v any) {} // want `anyparam: parameter typed as any`

func Load(id int, v interface{}) {} // want `anyparam: parameter typed as any`

type JSON = any

func Store(v JSON) {} // want `anyparam: parameter typed as any`

type Saver interface {
	Save(v any) error // want `anyparam: parameter typed as any`
}

type Hook func(v any) // want `anyparam: parameter typed as any`

type T struct{}

func (T) Put(v any) {} // want `anyparam: parameter typed as any`

//antislop:allow anyparam // want `antislop:allow anyparam needs a reason`
func Forward(v any) {}
