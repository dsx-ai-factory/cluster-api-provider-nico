// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package controllers

import (
	"slices"
	"testing"

	nicosdk "github.com/NVIDIA/infra-controller/rest-api/sdk/standard"

	infrav1 "github.com/dsx-ai-factory/cluster-api-provider-nico/api/v1alpha1"
	"github.com/dsx-ai-factory/cluster-api-provider-nico/internal/nicomachine"
)

func TestPartitionExpansionAcrossCapabilities(t *testing.T) {
	ib := func(name string, inactive bool) nicosdk.MachineCapability {
		cap := nicosdk.MachineCapability{Name: &name}
		cap.SetType("InfiniBand")
		cap.SetCount(1)
		if inactive {
			cap.InactiveDevices = []uint32{0}
		}
		return cap
	}
	gpu := func(name string, count uint32) nicosdk.MachineCapability {
		cap := nicosdk.MachineCapability{Name: &name}
		cap.SetType("GPU")
		cap.SetDeviceType("NVLink")
		cap.SetCount(count)
		return cap
	}
	a, b := ib("mlx5_a", false), ib("mlx5_b", false)
	for _, tt := range []struct {
		name    string
		rows    []nicosdk.MachineCapability
		wantIB  []string
		wantGPU []int32
	}{
		{"distinct devices", []nicosdk.MachineCapability{a, b}, []string{"mlx5_a", "mlx5_b"}, nil},
		{"reversed devices", []nicosdk.MachineCapability{b, a}, []string{"mlx5_a", "mlx5_b"}, nil},
		{"inactive last device", []nicosdk.MachineCapability{a, ib("mlx5_b", true)}, []string{"mlx5_a"}, nil},
		{"split GPU counts", []nicosdk.MachineCapability{gpu("gpu-a", 3), gpu("gpu-b", 1)}, nil, []int32{0, 1, 2, 3}},
		{"reversed GPU rows", []nicosdk.MachineCapability{gpu("gpu-b", 1), gpu("gpu-a", 3)}, nil, []int32{0, 1, 2, 3}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			machine := &infrav1.NicoMachine{Spec: infrav1.NicoMachineSpec{
				AutoNetwork: true, InstanceTypeID: "type", VPCID: "vpc",
			}}
			if len(tt.wantIB) > 0 {
				machine.Spec.InfinibandPartitionID = "ib-partition"
			}
			if len(tt.wantGPU) > 0 {
				machine.Spec.NVLinkLogicalPartitionID = "nvlink-partition"
			}
			instanceType := &nicosdk.InstanceType{MachineCapabilities: tt.rows}
			capabilities := nicomachine.ParseInstanceTypeCapabilities(instanceType)
			req, err := buildInstanceCreateRequest("machine", "tenant", machine, "cluster", "", capabilities, false)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, intf := range req.GetInfinibandInterfaces() {
				names = append(names, intf.GetDevice())
				if intf.GetDeviceInstance() != 0 {
					t.Errorf("expected index 0 within each InfiniBand capability, got %d", intf.GetDeviceInstance())
				}
			}
			slices.Sort(names)
			if !slices.Equal(names, tt.wantIB) {
				t.Errorf("InfiniBand devices %v, want %v", names, tt.wantIB)
			}
			var gpuIDs []int32
			for _, intf := range req.GetNvLinkInterfaces() {
				gpuIDs = append(gpuIDs, intf.GetDeviceInstance())
			}
			if !slices.Equal(gpuIDs, tt.wantGPU) {
				t.Errorf("NVLink GPU indices %v, want %v", gpuIDs, tt.wantGPU)
			}
			instance := &nicosdk.Instance{}
			instance.SetVpcId(machine.Spec.VPCID)
			instance.SetInstanceTypeId(machine.Spec.InstanceTypeID)
			instance.SetAutoNetwork(true)
			for _, device := range tt.wantIB {
				intf := nicosdk.InfiniBandInterface{Device: &device}
				intf.SetPartitionId(machine.Spec.InfinibandPartitionID)
				intf.SetDeviceInstance(0)
				intf.SetIsPhysical(true)
				instance.InfinibandInterfaces = append(instance.InfinibandInterfaces, intf)
			}
			for _, slot := range tt.wantGPU {
				intf := nicosdk.NVLinkInterface{DeviceInstance: &slot}
				intf.SetNvLinkLogicalPartitionId(machine.Spec.NVLinkLogicalPartitionID)
				instance.NvLinkInterfaces = append(instance.NvLinkInterfaces, intf)
			}
			if err := nicomachine.ValidateInstance(instance, *machine, instanceType); err != nil {
				t.Errorf("import with every attachment failed: %v", err)
			}
			if len(tt.wantIB) > 1 {
				instance.InfinibandInterfaces = instance.InfinibandInterfaces[1:]
			} else if len(tt.wantGPU) > 1 {
				instance.NvLinkInterfaces = instance.NvLinkInterfaces[:2]
			} else {
				return
			}
			if err := nicomachine.ValidateInstance(instance, *machine, instanceType); err == nil {
				t.Error("import accepted a partial list of attachments")
			}
		})
	}
}
