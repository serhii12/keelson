package good

type Reader interface{ Read() []byte }

type Number interface{ ~int | ~float64 }

type Names = []string

type ID string
