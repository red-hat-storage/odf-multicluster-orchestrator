package utils

import (
	"encoding/json"
	"fmt"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// WorkAgentAggregateToLabel is the OCM label that aggregates a ClusterRole
	// into the klusterlet work agent's (klusterlet-work-sa) permissions on the
	// spoke. Newer OCM versions no longer bind the work agent to the admin
	// ClusterRole for custom resources, so permissions for resources applied
	// via ManifestWork must be granted explicitly through this label (same
	// approach as Ramen's ramen-dr-cluster ManifestWork).
	WorkAgentAggregateToLabel = "open-cluster-management.io/aggregate-to-work"
)

// workAgentVerbs are the verbs the work agent needs to apply a manifest and
// clean it up on ManifestWork deletion: it GETs the resource, CREATEs it when
// missing or UPDATEs it when it differs (default Update strategy), and
// DELETEs it when the ManifestWork is removed. It never lists, watches or
// patches the resources it applies.
var workAgentVerbs = []string{"get", "create", "update", "delete"}

// BuildWorkAgentClusterRole marshals a ClusterRole that grants the klusterlet
// work agent on the spoke permission to manage the resources covered by the
// given rules. It is meant to be included as a manifest in the ManifestWork
// that delivers those resources: the work agent applies manifests in order,
// and on ManifestWork deletion it defers RBAC resources to be deleted last,
// so the grant stays in place while the other manifests are cleaned up.
//
// The verbs are set by this helper (see workAgentVerbs) and cannot be
// overridden by the caller, so grants stay limited to what the work agent
// actually needs.
func BuildWorkAgentClusterRole(name string, rules ...rbacv1.PolicyRule) ([]byte, error) {
	for i := range rules {
		rules[i].Verbs = workAgentVerbs
	}

	clusterRole := rbacv1.ClusterRole{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "rbac.authorization.k8s.io/v1",
			Kind:       "ClusterRole",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name: name,
		},
		Rules: rules,
	}
	AddLabel(&clusterRole, WorkAgentAggregateToLabel, "true")
	AddLabel(&clusterRole, CreatedByLabelKey, CreatorMulticlusterOrchestrator)

	clusterRoleJSON, err := json.Marshal(clusterRole)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal work agent ClusterRole %s: %w", name, err)
	}

	return clusterRoleJSON, nil
}
