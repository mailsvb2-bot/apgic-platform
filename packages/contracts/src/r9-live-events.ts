import type {ParticipantAttendance} from "./live-event-participant-attendance.ts";
import type {LiveEventNotice} from "./generated/apgic-v1";
/** R9 candidate contract: core owns registration; connector owns SFU media. */
export type LiveEventState = "DRAFT"|"PUBLISHED"|"LIVE"|"COMPLETED"|"CANCELLED";
export type LiveEventFormat = "WEBINAR"|"GROUP"|"WORKSHOP"|"QA"|"CONFERENCE";
export type LiveEvent = {
 id:string;organization_id:string;title:string;description:string;
 format:LiveEventFormat;starts_at:string;ends_at:string;capacity:number;
 registered:number;state:LiveEventState;price_minor:number;currency:string;
 recording_available:boolean;
 product_id?:string;
 commercial_status?:"FREE_REGISTRATION"|"PAYMENT_NOT_CONFIGURED"|"RESERVATION_ONLY";
 reserved?:number;
 paid_reservations_enabled?:boolean;
 reservation_release_available?:boolean;
 paid_cancel_available?:boolean;
 organizer_refund_requested?:number;
 organizer_refund_unconfirmed?:number;
 organizer_refund_confirmed?:number;
};
export type LiveRegistration = {
 id:string;event_id:string;identity_id:string;state:"REGISTERED"|"CANCELLED";registered_at:string;payment_verified?:boolean;event_state?:LiveEventState;notices?:LiveEventNotice[];attendance?:ParticipantAttendance;
};
export type LiveAccessEligibility = {
 allowed:boolean;reason_code:string;provider_ready:boolean;
};
/** Eligibility is NOT a join token; media credentials require certified provider execution. */
export function hasLiveMediaTicket(value:LiveAccessEligibility):false {
 void value;
 return false;
}

/** Distinct signed JOINED participants, never content or recording truth. */
export type LiveAttendanceSummary = {
 event_id:string;
 registered:number;
 joined_participants:number;
 media_ready_observations:number;
 total_connected_seconds:number;
 provider_join_facts:number;
 provider_leave_facts:number;
 verified_evidence:boolean;
};
