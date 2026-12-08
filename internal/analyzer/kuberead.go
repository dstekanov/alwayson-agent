package analyzer

import (
	"context"
	"errors"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// KubeReader reads object metadata. It does not write to the cluster.
type KubeReader struct {
	Client kubernetes.Interface
}

// Read implements ObjectReader.
func (k KubeReader) Read(ctx context.Context, kind, namespace, name string) (ObjectInfo, error) {
	if k.Client == nil || name == "" {
		return ObjectInfo{}, errors.New("kubernetes metadata reader is not configured")
	}
	switch kind {
	case "Pod", "":
		obj, err := k.Client.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
		return fromMeta("Pod", namespace, name, metaOf(obj, err))
	case "ReplicaSet":
		obj, err := k.Client.AppsV1().ReplicaSets(namespace).Get(ctx, name, metav1.GetOptions{})
		return fromMeta("ReplicaSet", namespace, name, metaOfRS(obj, err))
	case "Deployment":
		obj, err := k.Client.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
		return fromMeta("Deployment", namespace, name, metaOfDeploy(obj, err))
	case "StatefulSet":
		obj, err := k.Client.AppsV1().StatefulSets(namespace).Get(ctx, name, metav1.GetOptions{})
		return fromMeta("StatefulSet", namespace, name, metaOfSTS(obj, err))
	case "DaemonSet":
		obj, err := k.Client.AppsV1().DaemonSets(namespace).Get(ctx, name, metav1.GetOptions{})
		return fromMeta("DaemonSet", namespace, name, metaOfDS(obj, err))
	case "Job":
		obj, err := k.Client.BatchV1().Jobs(namespace).Get(ctx, name, metav1.GetOptions{})
		return fromMeta("Job", namespace, name, metaOfJob(obj, err))
	case "CronJob":
		obj, err := k.Client.BatchV1().CronJobs(namespace).Get(ctx, name, metav1.GetOptions{})
		return fromMeta("CronJob", namespace, name, metaOfCron(obj, err))
	case "Service":
		obj, err := k.Client.CoreV1().Services(namespace).Get(ctx, name, metav1.GetOptions{})
		return fromMeta("Service", namespace, name, metaOfSvc(obj, err))
	default:
		return ObjectInfo{Kind: kind, Namespace: namespace, Name: name, NotFound: true}, nil
	}
}

type metaBits struct {
	rv     string
	labels map[string]string
	owners []metav1.OwnerReference
	err    error
}

func metaOf(obj *corev1.Pod, err error) metaBits {
	if obj == nil {
		return metaBits{err: err}
	}
	return metaBits{rv: obj.ResourceVersion, labels: obj.Labels, owners: obj.OwnerReferences, err: err}
}

func metaOfRS(obj *appsv1.ReplicaSet, err error) metaBits {
	if obj == nil {
		return metaBits{err: err}
	}
	return metaBits{rv: obj.ResourceVersion, labels: obj.Labels, owners: obj.OwnerReferences, err: err}
}

func metaOfDeploy(obj *appsv1.Deployment, err error) metaBits {
	if obj == nil {
		return metaBits{err: err}
	}
	return metaBits{rv: obj.ResourceVersion, labels: obj.Labels, owners: obj.OwnerReferences, err: err}
}

func metaOfSTS(obj *appsv1.StatefulSet, err error) metaBits {
	if obj == nil {
		return metaBits{err: err}
	}
	return metaBits{rv: obj.ResourceVersion, labels: obj.Labels, owners: obj.OwnerReferences, err: err}
}

func metaOfDS(obj *appsv1.DaemonSet, err error) metaBits {
	if obj == nil {
		return metaBits{err: err}
	}
	return metaBits{rv: obj.ResourceVersion, labels: obj.Labels, owners: obj.OwnerReferences, err: err}
}

func metaOfJob(obj *batchv1.Job, err error) metaBits {
	if obj == nil {
		return metaBits{err: err}
	}
	return metaBits{rv: obj.ResourceVersion, labels: obj.Labels, owners: obj.OwnerReferences, err: err}
}

func metaOfCron(obj *batchv1.CronJob, err error) metaBits {
	if obj == nil {
		return metaBits{err: err}
	}
	return metaBits{rv: obj.ResourceVersion, labels: obj.Labels, owners: obj.OwnerReferences, err: err}
}

func metaOfSvc(obj *corev1.Service, err error) metaBits {
	if obj == nil {
		return metaBits{err: err}
	}
	return metaBits{rv: obj.ResourceVersion, labels: obj.Labels, err: err}
}

func fromMeta(kind, namespace, name string, bits metaBits) (ObjectInfo, error) {
	if bits.err != nil {
		if apierrors.IsNotFound(bits.err) {
			return ObjectInfo{Kind: kind, Namespace: namespace, Name: name, NotFound: true}, nil
		}
		return ObjectInfo{}, bits.err
	}
	info := ObjectInfo{Kind: kind, Namespace: namespace, Name: name, ResourceVersion: bits.rv, Labels: bits.labels}
	for _, owner := range bits.owners {
		info.Owners = append(info.Owners, Owner{Kind: owner.Kind, Name: owner.Name, Controller: owner.Controller != nil && *owner.Controller})
	}
	return info, nil
}
