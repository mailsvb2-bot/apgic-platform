import type {PublicBookableOfferList, PublicSpecialist, PublicSpecialistDirectory} from "./generated/apgic-v1";

export const PUBLIC_SPECIALIST_PAGE_SIZE = 10;
export const PUBLIC_SPECIALIST_MAX_OFFSET = 1000;
export const PUBLIC_SPECIALIST_TOPIC_LABELS = Object.freeze({anxiety:"Тревога и стресс",sleep:"Сон",relationships:"Отношения",career:"Карьера и работа"});
/** Only server-supported topics explicitly confirmed in the current HelpIntent may select a marketplace filter. */
export function confirmedSpecialistTopics(topics:readonly string[]):string[] {
  return [...new Set(topics.filter(topic=>Object.hasOwn(PUBLIC_SPECIALIST_TOPIC_LABELS,topic)))];
}
export function selectConfirmedSpecialistTopic(topics:readonly string[],preferred:string):string {
  const allowed=confirmedSpecialistTopics(topics);
  return allowed.includes(preferred)?preferred:allowed[0]??"";
}

const record = (value: unknown): value is Record<string, unknown> => !!value && typeof value === "object" && !Array.isArray(value);
const nonempty = (value: unknown): value is string => typeof value === "string" && value.trim().length > 0;
const strings = (value: unknown): value is string[] => Array.isArray(value) && value.every(nonempty);
const count = (value: unknown): value is number => typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
const keys = (value: Record<string, unknown>, allowed: readonly string[]) => Object.keys(value).every(key => allowed.includes(key));
const unique = (values: string[]) => new Set(values).size === values.length;

function trustPassport(value: unknown, topics: string[]) {
  if (!record(value) || !keys(value, ["completed", "policy_version", "reliability_percent", "reliability_sample", "topics"]) ||
      !count(value.completed) || !count(value.reliability_sample) || !nonempty(value.policy_version) || !Array.isArray(value.topics)) return false;
  const percent = value.reliability_percent;
  if (value.completed > value.reliability_sample || (value.reliability_sample < 5 ? percent !== undefined :
      typeof percent !== "number" || !Number.isFinite(percent) || percent < 0 || percent > 100)) return false;
  return value.topics.every(row => record(row) && keys(row, ["topic_id", "documented", "academy_courses"]) &&
    typeof row.topic_id === "string" && topics.includes(row.topic_id) && typeof row.documented === "boolean" && count(row.academy_courses)) &&
    unique(value.topics.map(row => row.topic_id));
}

export function isPublicSpecialist(value: unknown): value is PublicSpecialist {
  if (!record(value) || !keys(value, ["id", "display_name", "profession_code", "headline", "about", "experience_years",
      "published_topics", "languages", "limitations", "verified_review_count", "verified_rating", "trust_passport"])) return false;
  const p = value;
  return nonempty(p.id) && nonempty(p.display_name) && nonempty(p.profession_code) && typeof p.headline === "string" &&
    typeof p.about === "string" && count(p.experience_years) && p.experience_years <= 75 &&
    strings(p.published_topics) && p.published_topics.length > 0 && unique(p.published_topics) &&
    strings(p.languages) && strings(p.limitations) && count(p.verified_review_count) &&
    (p.verified_review_count < 5 ? p.verified_rating === undefined :
      typeof p.verified_rating === "number" && Number.isFinite(p.verified_rating) && p.verified_rating >= 1 && p.verified_rating <= 5) &&
    (p.trust_passport === undefined || trustPassport(p.trust_passport, p.published_topics));
}

export function decodePublicSpecialist(value: unknown, id: string): PublicSpecialist {
  if (!isPublicSpecialist(value) || value.id !== id) throw new Error("SPECIALIST_PROFILE_INVALID");
  return value;
}

export function decodePublicSpecialistPage(value: unknown, topic: string, offset: number, limit = PUBLIC_SPECIALIST_PAGE_SIZE): PublicSpecialistDirectory {
  if (!record(value) || !keys(value, ["profiles", "topic", "limit", "offset", "has_more", "policy_version", "sort"]) ||
      !count(offset) || offset > PUBLIC_SPECIALIST_MAX_OFFSET || !count(limit) || limit < 1 || limit > 20 ||
      value.offset !== offset || value.limit !== limit || value.topic !== topic || value.policy_version !== "qualification-v1" ||
      value.sort !== "DISPLAY_NAME_ASC" || typeof value.has_more !== "boolean" || !Array.isArray(value.profiles) ||
      value.profiles.length > limit || (value.has_more && value.profiles.length !== limit) ||
      !value.profiles.every(p => isPublicSpecialist(p) && (!topic || p.published_topics.includes(topic))) ||
      !unique(value.profiles.map(p => p.id))) throw new Error("SPECIALIST_DIRECTORY_INVALID");
  return value as unknown as PublicSpecialistDirectory;
}

export function decodePublicBookableOffers(value: unknown, id: string, publishedTopics?: readonly string[]): PublicBookableOfferList {
  if (!record(value) || !keys(value, ["specialist_id", "availability_rule", "offers"]) || value.specialist_id !== id ||
      value.availability_rule !== "CURRENT_ELIGIBLE_UNHELD_SLOTS" || !Array.isArray(value.offers) ||
      !value.offers.every(offer => record(offer) && keys(offer, ["id", "topic_id", "currency", "price_minor", "slots"]) &&
        nonempty(offer.id) && nonempty(offer.topic_id) && (!publishedTopics || publishedTopics.includes(offer.topic_id)) &&
        offer.currency === "RUB" && count(offer.price_minor) && offer.price_minor > 0 && Array.isArray(offer.slots) && offer.slots.length > 0 &&
        offer.slots.every(slot => record(slot) && keys(slot, ["slot_id", "starts_at", "ends_at"]) && nonempty(slot.slot_id) &&
          typeof slot.starts_at === "string" && typeof slot.ends_at === "string" && Number.isFinite(Date.parse(slot.starts_at)) &&
          Number.isFinite(Date.parse(slot.ends_at)) && Date.parse(slot.ends_at) > Date.parse(slot.starts_at)) &&
        unique(offer.slots.map(slot => slot.slot_id))) || !unique(value.offers.map(offer => offer.id))) throw new Error("SPECIALIST_OFFERS_INVALID");
  return value as unknown as PublicBookableOfferList;
}
