import assert from "node:assert/strict";
import test from "node:test";
import {validEntries,validHold} from "../../../packages/contracts/src/client-waitlist.ts";
test("waitlist contract refuses malformed candidate and unconfirmed hold",()=>{
  assert.equal(validEntries({entries:[]}),true);
  assert.equal(validEntries({entries:[{request:{id:"w",mode:"EARLIER",before:"2030-01-01"},candidates:[{slot:{id:"s",starts_at:"2030-01-01"},price_minor:0,currency:"RUB",display_name:"Test"}]}]}),false);
  assert.equal(validHold({id:"h",booking_id:"b",booking_state:"FAILED",expires_at:"2030-01-01"}),false);
});
