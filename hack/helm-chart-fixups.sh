#!/usr/bin/env bash
# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0

# Apply the transformations that Kubebuilder's generic Helm plugin cannot
# infer, and fail if the generated text they hook into ever changes:
#
# 1. The legacy chart exposes imagePullSecrets at the top level. Keep the
#    generated manager template otherwise identical to CAPLL.
# 2. The plugin copies the manager PodDisruptionBudget from config/manager
#    into chart/templates/extras without values. Gate it so it renders only
#    with the manager, only while manager.podDisruptionBudget.enabled is not
#    false, and only when more than one replica can actually serve.

set -euo pipefail

manager_template="${1:-chart/templates/manager/manager.yaml}"
pdb_template="${2:-chart/templates/extras/controller-manager.yaml}"
temporary="${manager_template}.tmp"
pdb_temporary="${pdb_template}.tmp"
trap 'rm -f "${temporary}" "${pdb_temporary}"' EXIT

old='{{- with .Values.manager.imagePullSecrets }}'
new='{{- with (coalesce .Values.manager.imagePullSecrets .Values.imagePullSecrets) }}'

sed "s|${old}|${new}|" "${manager_template}" > "${temporary}"
if cmp -s "${manager_template}" "${temporary}"; then
  echo "Helm manager imagePullSecrets hook was not found in ${manager_template}" >&2
  exit 1
fi

# The plugin rewrites this file from scratch on every run, so an unwrapped
# PodDisruptionBudget header is the anchor. A second run without regenerating
# finds the guard instead and fails rather than nesting it.
if [ ! -f "${pdb_template}" ] ||
  [ "$(sed -n '1,2p' "${pdb_template}")" != $'apiVersion: policy/v1\nkind: PodDisruptionBudget' ]; then
  echo "Helm manager PodDisruptionBudget was not found in ${pdb_template}" >&2
  exit 1
fi
# dig keeps `helm upgrade --reuse-values` working: values from an older
# release have no manager.podDisruptionBudget key.
{
  printf '%s\n' '{{- if and (or (not (hasKey .Values.manager "enabled")) .Values.manager.enabled) (dig "podDisruptionBudget" "enabled" true .Values.manager) (gt (int .Values.manager.replicas) 1) }}'
  cat "${pdb_template}"
  printf '%s\n' '{{- end }}'
} > "${pdb_temporary}"

# Write nothing until every anchor is found, so a failure leaves the
# generator output intact for the next run.
mv "${temporary}" "${manager_template}"
mv "${pdb_temporary}" "${pdb_template}"
