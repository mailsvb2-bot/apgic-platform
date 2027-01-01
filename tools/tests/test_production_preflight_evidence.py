from __future__ import annotations

import hashlib
import importlib.util
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import yaml


SCRIPT = Path(__file__).resolve().parents[1] / "production_preflight_evidence.py"
SPEC = importlib.util.spec_from_file_location("production_preflight_evidence", SCRIPT)
assert SPEC and SPEC.loader
module = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(module)


class ProductionPreflightEvidenceTests(unittest.TestCase):
    def setUp(self) -> None:
        self.tempdir = tempfile.TemporaryDirectory()
        self.addCleanup(self.tempdir.cleanup)
        self.root = Path(self.tempdir.name)
        self.original_root = module.ROOT
        module.ROOT = self.root
        self.addCleanup(setattr, module, "ROOT", self.original_root)
        validator_patch = patch.object(module.launch_config_guard, "validate_launch_configuration")
        self.semantic_validator = validator_patch.start()
        self.addCleanup(validator_patch.stop)

    def write_yaml(self, rel: str, data: dict) -> None:
        path = self.root / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(yaml.safe_dump(data, sort_keys=True), encoding="utf-8")

    def write_bytes(self, rel: str, data: bytes) -> None:
        path = self.root / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)

    def seed_canonical_binding(self) -> None:
        canon_bytes = b"canonical-v7-final-test"
        canon_sha = hashlib.sha256(canon_bytes).hexdigest()
        meta = {
            "registry_version": "1.0",
            "canon_execution_baseline": "v7-final-qa-strict-non-custodial",
            "canonical_docx_sha256": canon_sha,
        }
        registry_meta = {**meta, "native_delivery": "PARALLEL_R0_R4"}
        self.write_yaml("canon/requirements/registry.yaml", {"meta": registry_meta, "requirements": []})
        coverage = self.root / "canon/requirements/coverage.json"
        coverage.parent.mkdir(parents=True, exist_ok=True)
        coverage.write_text(json.dumps({"meta": meta, "sections": []}), encoding="utf-8")
        self.write_yaml("canon/requirements/approved-rfcs.yaml", {"rfcs": []})
        self.write_yaml("canon/baseline/APGIC_Requirement_Registry_v7_FINAL.yaml", {"meta": registry_meta})
        baseline_coverage = self.root / "canon/baseline/APGIC_Canon_Coverage_v7_FINAL.json"
        baseline_coverage.parent.mkdir(parents=True, exist_ok=True)
        baseline_coverage.write_text(json.dumps({"meta": meta}), encoding="utf-8")
        self.write_bytes(
            "canon/APGIC_Единое_каноническое_ТЗ_исполняемый_канон_v7_FINAL.docx",
            canon_bytes,
        )
        self.write_yaml("canon/contracts/provider-terminology.yaml", {"version": "v1"})
        self.write_bytes("contracts/openapi/apgic-v1.yaml", b"openapi: 3.1.0\n")
        self.write_bytes("contracts/jsonschema/test.schema.json", b'{"type":"object"}\n')
        self.write_yaml("contracts/testing/state-machine.yaml", {"version": "v1"})

    def production_config(self) -> dict:
        config = {
            "environment": "PRODUCTION",
            "production_approved": True,
        }
        for field in module.PROFILE_POLICY_FIELDS["R0"]:
            rel = f"config/policies/{field}.yaml"
            self.write_yaml(rel, {"version": field + "-v1"})
            config[field] = rel
        return config

    def test_semantic_policy_validation_invoked_before_evidence(self) -> None:
        self.seed_canonical_binding()
        self.write_yaml("config/launch.production.yaml", self.production_config())
        module.build_evidence("a" * 40, "R0", "config/launch.production.yaml")
        self.semantic_validator.assert_called_once_with("config/launch.production.yaml", "production", "R0")

    def test_semantic_validator_rejection_does_not_generate_proof(self) -> None:
        self.seed_canonical_binding()
        self.write_yaml("config/launch.production.yaml", self.production_config())
        self.semantic_validator.side_effect = SystemExit(1)
        with self.assertRaises(SystemExit):
            module.build_evidence("a" * 40, "R0", "config/launch.production.yaml")

    def test_build_evidence_binds_exact_candidate_and_policy_hashes(self) -> None:
        self.seed_canonical_binding()
        self.write_yaml("config/launch.production.yaml", self.production_config())

        evidence = module.build_evidence(
            "a" * 40,
            "R0",
            "config/launch.production.yaml",
        )

        self.assertEqual(evidence["schema_version"], "production-preflight-evidence-v1")
        self.assertEqual(evidence["candidate_sha"], "a" * 40)
        self.assertEqual(evidence["release_profile"], "R0")
        self.assertFalse(evidence["production_promotion_eligible"])
        self.assertIn("EXACT_CANDIDATE_STAGING_E2E_EVIDENCE_REQUIRED", evidence["promotion_blockers"])
        self.assertIn("PRODUCTION_IDENTITY_MFA_AND_TENANT_PROOF_REQUIRED", evidence["promotion_blockers"])
        self.assertFalse(evidence["production_release"])
        self.assertEqual(
            set(evidence["policy_artifacts"]),
            set(module.PROFILE_POLICY_FIELDS["R0"]),
        )
        for row in evidence["policy_artifacts"].values():
            self.assertEqual(len(row["sha256"]), 64)
        binding = evidence["canonical_binding"]
        self.assertEqual(binding["registry_version"], "1.0")
        self.assertEqual(binding["canon_execution_baseline"], "v7-final-qa-strict-non-custodial")
        self.assertEqual(len(binding["requirement_registry_revision"]), 64)
        self.assertEqual(len(binding["contract_schema_registry_revision"]), 64)
        self.assertIn("canon/requirements/registry.yaml", binding["requirement_artifacts"])
        self.assertIn("contracts/openapi/apgic-v1.yaml", binding["contract_schema_artifacts"])

    def test_approved_configuration_cannot_be_promoted_to_release(self) -> None:
        self.seed_canonical_binding()
        self.write_yaml("config/launch.production.yaml", self.production_config())
        for profile in module.PROFILE_POLICY_FIELDS:
            config = self.production_config()
            for field in module.PROFILE_POLICY_FIELDS[profile]:
                if field not in config:
                    rel = f"config/policies/{field}.yaml"
                    self.write_yaml(rel, {"version": field + "-v1"})
                    config[field] = rel
            self.write_yaml("config/launch.production.yaml", config)
            with self.subTest(profile=profile):
                evidence = module.build_evidence("d" * 40, profile, "config/launch.production.yaml")
                self.assertFalse(evidence["production_promotion_eligible"])
                self.assertFalse(evidence["production_release"])
                self.assertGreaterEqual(len(evidence["promotion_blockers"]), 5)

    def test_ci_only_or_unapproved_config_cannot_create_production_evidence(self) -> None:
        self.seed_canonical_binding()
        config = self.production_config()
        config["environment"] = "CI"
        config["production_approved"] = False
        self.write_yaml("config/launch.ci.yaml", config)

        with self.assertRaises(SystemExit):
            module.build_evidence("b" * 40, "R0", "config/launch.ci.yaml")

    def test_candidate_sha_must_be_exact_lowercase_git_sha(self) -> None:
        self.seed_canonical_binding()
        self.write_yaml("config/launch.production.yaml", self.production_config())

        for candidate in ("abc", "A" * 40, "g" * 40):
            with self.subTest(candidate=candidate), self.assertRaises(SystemExit):
                module.build_evidence(candidate, "R0", "config/launch.production.yaml")



    def test_canonical_docx_mismatch_fails_closed(self) -> None:
        self.seed_canonical_binding()
        self.write_bytes(
            "canon/APGIC_Единое_каноническое_ТЗ_исполняемый_канон_v7_FINAL.docx",
            b"tampered",
        )
        self.write_yaml("config/launch.production.yaml", self.production_config())

        with self.assertRaises(SystemExit):
            module.build_evidence("c" * 40, "R0", "config/launch.production.yaml")

    def test_frozen_companion_metadata_are_independently_bound(self) -> None:
        self.seed_canonical_binding()
        binding = module.build_canonical_binding()
        self.assertEqual(binding["registry_version"], "1.0")
        registry = yaml.safe_load((self.root / "canon/requirements/registry.yaml").read_text(encoding="utf-8"))
        coverage = json.loads((self.root / "canon/requirements/coverage.json").read_text(encoding="utf-8"))
        self.assertNotEqual(registry["meta"], coverage["meta"])
        self.assertTrue(module.frozen_canon_metadata_matches(registry, coverage, root=self.root))

    def test_working_metadata_revision_without_frozen_revision_is_not_bound(self) -> None:
        self.seed_canonical_binding()
        registry = yaml.safe_load((self.root / "canon/requirements/registry.yaml").read_text(encoding="utf-8"))
        registry["meta"]["native_delivery"] = "OTHER_REVISION"
        self.write_yaml("canon/requirements/registry.yaml", registry)
        with self.assertRaises(SystemExit):
            module.build_canonical_binding()

    def test_nested_contract_changes_are_bound_to_release_revision(self) -> None:
        self.seed_canonical_binding()
        nested = "contracts/jsonschema/payments/v2/settlement.schema.json"
        self.write_bytes(nested, b'{"type":"object"}\n')
        first = module.build_canonical_binding()
        self.assertIn(nested, first["contract_schema_artifacts"])
        self.write_bytes(nested, b'{"type":"array"}\n')
        second = module.build_canonical_binding()
        self.assertNotEqual(
            first["contract_schema_registry_revision"],
            second["contract_schema_registry_revision"],
        )

    def test_contract_revision_changes_when_contract_bytes_change(self) -> None:
        self.seed_canonical_binding()
        first = module.build_canonical_binding()["contract_schema_registry_revision"]
        self.write_bytes("contracts/jsonschema/test.schema.json", b'{"type":"string"}\n')
        second = module.build_canonical_binding()["contract_schema_registry_revision"]
        self.assertNotEqual(first, second)


if __name__ == "__main__":
    unittest.main()
