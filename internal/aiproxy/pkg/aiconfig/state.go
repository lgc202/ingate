package aiconfig

import (
	"maps"
	"slices"
	"strings"

	"buf.build/go/protovalidate"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	"google.golang.org/protobuf/proto"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
)

// resourceState 保存已接受的资源、入口与认证引用索引；更新先构建候选，不修改旧状态。
// 单个订阅循环拥有写入权，查询只持有独立的不可变 entryConfig。
type resourceState struct {
	resources map[string]versionedResource
	byEntry   map[hostKey]map[string]bool
	// byAuthentication 关联认证资源名与模型规则或 MCP 路由名，缺失的认证也保留使用者索引。
	byAuthentication    map[string]map[string]bool
	views               map[hostKey]*entryConfig
	consumerKeys        *consumerKeyTable
	modelAuthorizations *modelAuthorizationTable
}

type versionedResource struct {
	version string
	message *aidataplanev1.Resource
}

// apply 把一批更新与删除作为一个候选校验；失败时资源、版本及运行索引全部保旧。
// 顶层表浅复制，未变的 protobuf 和入口视图复用；只重建旧、新引用涉及的入口。
func (s *resourceState) apply(response *discoveryv3.DeltaDiscoveryResponse) (*resourceState, error) {
	if response.TypeUrl != aidataplanev1.ResourceType {
		return nil, &resourceRejection{kind: "unexpected_type_url"}
	}

	if response.Nonce == "" {
		return nil, &resourceRejection{kind: "missing_nonce"}
	}

	changes, err := s.decodeChanges(response)
	if err != nil {
		return nil, err
	}

	next := &resourceState{
		resources:           make(map[string]versionedResource, len(s.resources)+len(changes)),
		byEntry:             make(map[hostKey]map[string]bool, len(s.byEntry)),
		byAuthentication:    make(map[string]map[string]bool, len(s.byAuthentication)),
		views:               make(map[hostKey]*entryConfig, len(s.views)),
		consumerKeys:        s.consumerKeys,
		modelAuthorizations: s.modelAuthorizations,
	}
	maps.Copy(next.resources, s.resources)
	maps.Copy(next.byEntry, s.byEntry)
	maps.Copy(next.byAuthentication, s.byAuthentication)
	maps.Copy(next.views, s.views)

	affected := make(map[hostKey]bool)
	changedReferences := make(map[string]bool)
	consumerKeysChanged := false
	modelAuthorizationsChanged := false
	for name, resource := range changes {
		previous := s.resources[name]
		if resource.message != nil {
			next.resources[name] = resource
		} else {
			delete(next.resources, name)
		}

		if previous.message == resource.message {
			continue
		}

		if previous.message.GetConsumerKey() != nil || resource.message.GetConsumerKey() != nil {
			consumerKeysChanged = true
		}

		if previous.message.GetModelRouteAuthorization() != nil || resource.message.GetModelRouteAuthorization() != nil {
			modelAuthorizationsChanged = true
		}

		oldReferences := resourceAuthenticationRefs(previous.message)
		newReferences := resourceAuthenticationRefs(resource.message)
		for _, reference := range oldReferences {
			if !slices.Contains(newReferences, reference) {
				next.changeAuthentication(reference, name, false, changedReferences)
			}
		}

		for _, reference := range newReferences {
			if !slices.Contains(oldReferences, reference) {
				next.changeAuthentication(reference, name, true, changedReferences)
			}
		}

		for _, key := range resourceEntries(previous.message) {
			next.changeEntry(key, name, false, affected)
		}

		for _, key := range resourceEntries(resource.message) {
			next.changeEntry(key, name, true, affected)
		}
	}

	for reference := range changedReferences {
		if len(next.byAuthentication[reference]) == 0 {
			delete(next.byAuthentication, reference)
		}
	}

	// 所有规则索引更新完后再标记凭据影响范围，避免受 map 遍历顺序影响。
	for name, change := range changes {
		if change.message == s.resources[name].message {
			continue
		}

		if change.message.GetAuthentication() == nil && s.resources[name].message.GetAuthentication() == nil {
			continue
		}

		for _, state := range []*resourceState{s, next} {
			for resource := range state.byAuthentication[name] {
				for _, key := range resourceEntries(state.resources[resource].message) {
					affected[key] = true
				}
			}
		}
	}

	for key := range affected {
		view, err := next.buildEntry(key)
		if err != nil {
			return nil, err
		}

		if view == nil {
			delete(next.views, key)
			delete(next.byEntry, key)
		} else {
			next.views[key] = view
		}
	}

	if consumerKeysChanged {
		table, err := next.buildConsumerKeys()
		if err != nil {
			return nil, err
		}

		next.consumerKeys = table
	}

	if modelAuthorizationsChanged {
		table, err := next.buildModelAuthorizations()
		if err != nil {
			return nil, err
		}

		next.modelAuthorizations = table
	}

	return next, nil
}

func (s *resourceState) decodeChanges(response *discoveryv3.DeltaDiscoveryResponse) (map[string]versionedResource, error) {
	changes := make(map[string]versionedResource, len(response.Resources)+len(response.RemovedResources))
	for _, resource := range response.Resources {
		if resource.GetName() == "" || resource.GetVersion() == "" || resource.GetResource() == nil {
			return nil, &resourceRejection{name: resource.GetName(), kind: "missing_metadata"}
		}

		if _, exists := changes[resource.Name]; exists {
			return nil, &resourceRejection{name: resource.Name, kind: "duplicate_update"}
		}

		message := new(aidataplanev1.Resource)
		if err := resource.Resource.UnmarshalTo(message); err != nil {
			if message.GetAuthentication() != nil || strings.HasPrefix(resource.Name, "authentication/") {
				return nil, &resourceRejection{name: resource.Name, kind: "invalid_authentication_payload"}
			}

			return nil, &resourceRejection{name: resource.Name, kind: "invalid_payload", cause: err}
		}

		if message.Name != resource.Name {
			return nil, &resourceRejection{name: resource.Name, kind: "name_mismatch"}
		}

		if authentication := message.GetAuthentication(); authentication != nil {
			if err := protovalidate.Validate(authentication); err != nil {
				// 校验错误可能包含 API Key 原文，不保留原因链。
				return nil, &resourceRejection{name: resource.Name, kind: "invalid_authentication_payload"}
			}
		}

		previous := s.resources[resource.Name]
		if proto.Equal(previous.message, message) {
			message = previous.message
		}

		changes[resource.Name] = versionedResource{version: resource.Version, message: message}
	}

	for _, name := range response.RemovedResources {
		if _, exists := changes[name]; name == "" || exists {
			return nil, &resourceRejection{name: name, kind: "invalid_removal"}
		}

		changes[name] = versionedResource{}
	}

	return changes, nil
}

func (s *resourceState) changeEntry(key hostKey, name string, add bool, affected map[hostKey]bool) {
	if !affected[key] {
		s.byEntry[key] = maps.Clone(s.byEntry[key])
		if s.byEntry[key] == nil {
			s.byEntry[key] = make(map[string]bool)
		}

		affected[key] = true
	}

	if add {
		s.byEntry[key][name] = true
	} else {
		delete(s.byEntry[key], name)
	}
}

func (s *resourceState) changeAuthentication(reference, resource string, add bool, changed map[string]bool) {
	if !changed[reference] {
		s.byAuthentication[reference] = maps.Clone(s.byAuthentication[reference])
		if s.byAuthentication[reference] == nil {
			s.byAuthentication[reference] = make(map[string]bool)
		}

		changed[reference] = true
	}

	if add {
		s.byAuthentication[reference][resource] = true
	} else {
		delete(s.byAuthentication[reference], resource)
	}
}
