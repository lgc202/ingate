package dataplane

import aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"

// AIResource 是一个由作用域和名称定位的只读 AI ADS 编译输入。
type AIResource interface {
	Equal(AIResource) bool
	Compile(string) (*aidataplanev1.Resource, error)
}
