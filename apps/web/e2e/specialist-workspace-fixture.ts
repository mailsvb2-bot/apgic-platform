import type {Route} from "@playwright/test";
export function specialistWorkspaceFixture(route:Route,entries:unknown[],identity="123e4567-e89b-42d3-a456-426614174000"){
 const url=new URL(route.request().url());
 return {identity_id:identity,from:url.searchParams.get("from"),until:url.searchParams.get("until"),entries};
}
