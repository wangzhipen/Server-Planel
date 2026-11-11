"""Regression checks prevent an audit from silently promoting missing evidence."""
import csv,unittest
from copy import deepcopy
from pathlib import Path
from validate_product_maturity_audit import validate_rows

class MatrixEvidenceTests(unittest.TestCase):
 @classmethod
 def setUpClass(cls):
  root=Path(__file__).resolve().parents[2]
  with (root/'docs/archive/product-maturity-matrix-2026-10-09.csv').open(encoding='utf-8-sig',newline='') as f:cls.rows=list(csv.DictReader(f))
 def test_delivered_rows_are_structurally_valid(self):
  self.assertEqual(validate_rows(self.rows),[])
 def test_duplicate_id_is_rejected(self):
  self.assertIn('Duplicate feature identifiers',validate_rows([self.rows[0],self.rows[0]]))
 def test_missing_evidence_is_rejected(self):
  rows=deepcopy(self.rows[:1]);rows[0]['证据']=''
  self.assertTrue(any('empty 证据' in e for e in validate_rows(rows)))
 def test_unscoped_pass_is_rejected(self):
  rows=deepcopy(self.rows[:1]);rows[0]['功能状态']='已实现且实测通过';rows[0]['验证状态']='源码存在'
  self.assertTrue(any('pass provenance' in e for e in validate_rows(rows)))
 def test_invented_state_is_rejected(self):
  rows=deepcopy(self.rows[:1]);rows[0]['功能状态']='所有功能通过'
  self.assertTrue(any('unknown state' in e for e in validate_rows(rows)))
 def test_no_features_is_rejected(self):
  self.assertTrue(validate_rows([]))
if __name__=='__main__':unittest.main()
