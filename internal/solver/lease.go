// Copyright (c) 2026 contentways
// SPDX-License-Identifier: Apache-2.0

package solver

import (
	"context"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/klog/v2"
)

// acquireLease serializes the read-modify-write cycle across chart replicas.
// The lease outlives the request deadline, so no renewal goroutine is needed.
func (s *Solver) acquireLease(ctx context.Context) (func(), error) {
	if s.leaseName == "" {
		return func() {}, nil
	}
	leases := s.kube.CoordinationV1().Leases(s.leaseNamespace)
	holder := string(uuid.NewUUID())
	var release func()
	err := wait.PollUntilContextCancel(ctx, 250*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		l, err := leases.Get(ctx, s.leaseName, metav1.GetOptions{})
		if err != nil {
			return false, err
		}
		spec := &l.Spec
		if spec.HolderIdentity != nil && *spec.HolderIdentity != "" {
			if spec.RenewTime == nil || spec.LeaseDurationSeconds == nil {
				return false, fmt.Errorf("invalid held lease %s", l.Name)
			}
			if time.Now().Before(spec.RenewTime.Add(time.Duration(*spec.LeaseDurationSeconds) * time.Second)) {
				return false, nil
			}
		}
		spec.HolderIdentity = &holder
		spec.RenewTime = new(metav1.NewMicroTime(time.Now()))
		spec.LeaseDurationSeconds = new(int32(2 * requestTimeout / time.Second))
		held, err := leases.Update(ctx, l, metav1.UpdateOptions{})
		if apierrors.IsConflict(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		release = func() {
			// Use the acquired resourceVersion so a successor cannot be unlocked.
			cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			held.Spec.HolderIdentity = nil
			if _, err := leases.Update(cleanup, held, metav1.UpdateOptions{}); err != nil {
				klog.ErrorS(err, "failed to release DNS lease", "lease", held.Name)
			}
		}
		return true, nil
	})
	if err != nil {
		return nil, fmt.Errorf("acquiring DNS lease: %w", err)
	}
	return release, nil
}
