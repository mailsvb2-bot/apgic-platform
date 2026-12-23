import type { ConsultationJoinGrant, ConsultationReadySnapshot } from './generated/apgic-v1';

const bookingIDPattern = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;
const bookingStates = new Set(['HELD','PENDING_PAYMENT','CONFIRMED','CANCELLED','EXPIRED','COMPLETED','NO_SHOW']);
const consultationStates = new Set(['SCHEDULED','READY','IN_PROGRESS','RECOVERING','TECHNICAL_FAILURE','COMPLETED']);
const timestamp = (value: unknown): value is string => typeof value === 'string' && Number.isFinite(Date.parse(value));

export function validConsultationBookingID(value: string): boolean { return bookingIDPattern.test(value); }
export function requireConsultationReadiness(data: unknown, id: string): ConsultationReadySnapshot {
  const r = data as Partial<ConsultationReadySnapshot> | null;
  if (!r || r.booking_id !== id || !validConsultationBookingID(id) ||
      (r.role !== 'CLIENT' && r.role !== 'SPECIALIST') || !bookingStates.has(r.booking_state ?? '') ||
      !timestamp(r.opens_at) || !timestamp(r.closes_at) || Date.parse(r.opens_at) >= Date.parse(r.closes_at) ||
      (r.consultation_state !== undefined && !consultationStates.has(r.consultation_state)) ||
      (r.client_ready_at !== undefined && !timestamp(r.client_ready_at)) ||
      (r.specialist_ready_at !== undefined && !timestamp(r.specialist_ready_at))) throw new Error('CONSULT_READINESS_INVALID');
  return r as ConsultationReadySnapshot;
}
export function consultationMayRequestRoom(r: ConsultationReadySnapshot | null): boolean {
  return Boolean(r && r.booking_state === 'CONFIRMED' && r.client_ready_at && r.specialist_ready_at &&
    r.consultation_state !== 'COMPLETED' && r.consultation_state !== 'TECHNICAL_FAILURE');
}
export function requireConsultationRoomGrant(data: unknown, id: string, now = Date.now()): ConsultationJoinGrant {
  const g = data as Partial<ConsultationJoinGrant> | null;
  if (!g || g.booking_id !== id || g.credential_scope !== 'ROOM_JOIN' ||
      typeof g.provider_instance_id !== 'string' || !g.provider_instance_id ||
      typeof g.join_uri !== 'string' || !g.join_uri.startsWith('https://') ||
      !timestamp(g.credential_expires_at) || Date.parse(g.credential_expires_at) <= now ||
      g.reason_code !== 'COMM_JOIN_ALLOWED') throw new Error('COMM_JOIN_GRANT_INVALID');
  const uri = new URL(g.join_uri);
  if (uri.protocol !== 'https:' || uri.username || uri.password || !uri.hostname) throw new Error('COMM_JOIN_GRANT_INVALID');
  return g as ConsultationJoinGrant;
}

/** A late response from an earlier screen, account, booking, or denied read
 * cannot open a provider credential. This is UI lifetime protection only;
 * the server remains the sole owner of participant and entitlement checks. */
export function createConsultationViewAuthority() {
  let revision = 0;
  return { invalidate: () => { revision++; }, capture: () => { const current = revision; return () => revision === current; } };
}
