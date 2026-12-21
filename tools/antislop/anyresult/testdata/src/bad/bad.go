package bad

func Get() any { return nil } // want `anyresult: result typed as any`

func Pair() (int, interface{}) { return 0, nil } // want `anyresult: result typed as any`

type Getter interface {
	Get() any // want `anyresult: result typed as any`
}

type Loader func() any // want `anyresult: result typed as any`

type T struct{}

func (T) Load() any { return nil } // want `anyresult: result typed as any`
