// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package nicomachine

import (
	"fmt"
	"math"
	"slices"
	"strings"

	infrav1 "github.com/dsx-ai-factory/cluster-api-provider-nico/api/v1alpha1"

	nicosdk "github.com/NVIDIA/infra-controller/rest-api/sdk/standard"
)

const (
	machineCapabilityTypeInfiniBand = "InfiniBand"

	// NICo spells NVLink capabilities several ways: a capability type of its
	// own ("NVLink", "NVLink Interface") or a GPU capability whose device type
	// names NVLink. Match on the substring rather than enumerating them.
	nvLinkCapabilityMarker = "nvlink"
)

// InfiniBandDevice identifies a port within a named NICo capability.
type InfiniBandDevice struct {
	Name     string
	Instance int32
}

// InstanceTypeCapabilities contains the device information needed to expand
// partition-level NicoMachine requests.
type InstanceTypeCapabilities struct {
	InfiniBandActiveDevices []InfiniBandDevice
	InfiniBandSupported     bool
	NVLinkActiveDeviceIDs   []int32
	NVLinkSupported         bool
}

// ValidatePartitionSupport verifies that the instance type can satisfy the
// requested partition expansions.
func (c InstanceTypeCapabilities) ValidatePartitionSupport(spec infrav1.NicoMachineSpec) error {
	if spec.InfinibandPartitionID != "" {
		if !c.InfiniBandSupported {
			return fmt.Errorf("instance type %q does not support InfiniBand", spec.InstanceTypeID)
		}
		if len(c.InfiniBandActiveDevices) == 0 {
			return fmt.Errorf("instance type %q has no active InfiniBand devices", spec.InstanceTypeID)
		}
	}
	if spec.NVLinkLogicalPartitionID != "" {
		if !c.NVLinkSupported {
			return fmt.Errorf("instance type %q does not support NVLink", spec.InstanceTypeID)
		}
		if len(c.NVLinkActiveDeviceIDs) == 0 {
			return fmt.Errorf("instance type %q has no active NVLink devices", spec.InstanceTypeID)
		}
	}
	return nil
}

// ParseInstanceTypeCapabilities extracts active InfiniBand and NVLink devices
// from a NICo instance type.
func ParseInstanceTypeCapabilities(instanceType *nicosdk.InstanceType) InstanceTypeCapabilities {
	if instanceType == nil {
		return InstanceTypeCapabilities{}
	}

	result := InstanceTypeCapabilities{}
	var gpuOffset int64

	for _, capability := range instanceType.GetMachineCapabilities() {
		if isInfiniBandCapability(capability) {
			result.InfiniBandSupported = true
			for _, id := range getActiveDeviceIDs(capability) {
				result.InfiniBandActiveDevices = append(result.InfiniBandActiveDevices, InfiniBandDevice{
					Name: capability.GetName(), Instance: id,
				})
			}
		}
		if isNVLinkCapability(capability) {
			result.NVLinkSupported = true
			// NICo numbers NVLink GPU indices across all capability rows.
			for _, id := range getActiveDeviceIDs(capability) {
				index := gpuOffset + int64(id)
				if index > math.MaxInt32 {
					break
				}
				result.NVLinkActiveDeviceIDs = append(result.NVLinkActiveDeviceIDs, int32(index))
			}
			gpuOffset += int64(capability.GetCount())
		}
	}

	return result
}

func isInfiniBandCapability(capability nicosdk.MachineCapability) bool {
	return capability.GetType() == machineCapabilityTypeInfiniBand && capability.GetName() != ""
}

func isNVLinkCapability(capability nicosdk.MachineCapability) bool {
	return namesNVLink(capability.GetType()) || namesNVLink(capability.GetDeviceType())
}

func namesNVLink(value string) bool {
	return strings.Contains(strings.ToLower(value), nvLinkCapabilityMarker)
}

func getActiveDeviceIDs(capability nicosdk.MachineCapability) []int32 {
	inactiveDevices := capability.GetInactiveDevices()
	active := make([]int32, 0, capability.GetCount())
	for deviceID := range capability.GetCount() {
		if deviceID > math.MaxInt32 {
			break
		}
		if !slices.Contains(inactiveDevices, deviceID) {
			active = append(active, int32(deviceID))
		}
	}
	return active
}
