package etcdauth

// RolePermission is one key permission of an etcd role.
type RolePermission struct {
	// Namespace is the namespace whose key prefix the permission covers. It is
	// empty when AllNamespaces is set.
	Namespace string
	// AllNamespaces covers the whole key space.
	AllNamespaces bool
	// Write is READWRITE; otherwise the permission is READ.
	Write bool
}
