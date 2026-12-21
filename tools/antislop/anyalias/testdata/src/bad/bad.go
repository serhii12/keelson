package bad

type Payload = any // want `anyalias: type Payload hides any`

type Event interface{} // want `anyalias: type Event hides any`

type Blob any // want `anyalias: type Blob hides any`

type Message = Payload // want `anyalias: type Message hides any`
