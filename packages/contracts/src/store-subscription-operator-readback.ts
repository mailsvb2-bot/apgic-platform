import type {FinanceStoreSubscriptionReadback as Readback} from "./generated/apgic-v1";
const uuid=/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;
export const validSubscriptionID=(v:unknown):v is string=>typeof v==="string"&&uuid.test(v);
const date=(v:unknown):v is string=>typeof v==="string"&&Number.isFinite(Date.parse(v));
const sequence=(v:unknown):v is string=>typeof v==="string"&&/^(0|[1-9][0-9]{0,19})$/.test(v);
export function requireStoreSubscriptionOperatorReadback(raw:unknown,id:string,operator:string):Readback{
 const invalid=()=>Error("STORE_SUBSCRIPTION_DIAGNOSIS_INVALID");
 if(!raw||typeof raw!=="object")throw invalid();
 const r=raw as Readback;
 if(r.entitlement_id!==id||r.operator_identity_id!==operator||![r.entitlement_id,r.operator_identity_id,r.original_order_id].every(validSubscriptionID)
 ||!date(r.observed_at)||!["APPLE_IAP","GOOGLE_PLAY_BILLING"].includes(r.store_method)||!["SIGNED_ORIGINAL_CAPTURE","NOT_PROVEN"].includes(r.original_capture_proof)
 ||!["INITIAL_PURCHASE","ACTIVE","GRACE","HOLD","EXPIRED","REVOKED","REVIEW_REQUIRED","UNVERIFIED"].includes(r.effective_access_state)||typeof r.subject_restricted!=="boolean"
 ||!["SIGNED_NONFINANCIAL_OBSERVATION","LEGACY_LOCAL_RECORD","NO_PROJECTION","REVIEW_REQUIRED"].includes(r.latest_evidence)||r.renewal_evidence!=="NOT_CONFIGURED"||r.period_end_known!==false
 ||!sequence(r.last_transport_sequence)||!sequence(r.next_expected_transport_sequence)||BigInt(r.next_expected_transport_sequence)!==BigInt(r.last_transport_sequence)+1n
 ||![r.signed_applied_observations,r.signed_stale_observations,r.deferred_receipts].every(v=>Number.isSafeInteger(v)&&v>=0))throw invalid();
 if(r.original_capture_proof==="SIGNED_ORIGINAL_CAPTURE"?(!Number.isSafeInteger(r.original_captured_minor)||Number(r.original_captured_minor)<=0||typeof r.original_currency!=="string"||!/^[A-Z]{3}$/.test(r.original_currency)||!date(r.original_verified_at)):(r.original_captured_minor!==undefined||r.original_currency!==undefined||r.original_verified_at!==undefined))throw invalid();
 if(r.last_domain_sequence!==undefined&&(!sequence(r.last_domain_sequence)||r.last_domain_sequence==="0"))throw invalid();
 if(r.latest_event_type!==undefined?!["RENEWAL","REFUND","REVOCATION","CHARGEBACK","GRACE_STARTED","HOLD_STARTED","EXPIRED"].includes(r.latest_event_type)||!date(r.latest_event_at)||r.last_domain_sequence===undefined:r.latest_event_at!==undefined||(r.last_domain_sequence!==undefined&&r.latest_evidence!=="REVIEW_REQUIRED"))throw invalid();
 if(r.latest_evidence==="SIGNED_NONFINANCIAL_OBSERVATION"&&(!r.latest_event_type||!["GRACE_STARTED","HOLD_STARTED","EXPIRED","REVOCATION"].includes(r.latest_event_type)||r.signed_applied_observations<1))throw invalid();
 if(r.latest_evidence==="NO_PROJECTION"&&r.latest_event_type!==undefined)throw invalid();
 return r;
}
