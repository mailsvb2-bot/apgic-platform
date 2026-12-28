import {test} from "node:test";
import assert from "node:assert/strict";
import {liveEventCatalogPath,readLiveEventCatalogPage} from "./live-event-catalog.ts";
const ids=Array.from({length:101},(_,i)=>"00000000-0000-0000-0000-"+String(i+1).padStart(12,"0"));
const events=ids.map(id=>({id,starts_at:"2030-01-01T10:00:00Z"}));
test("public catalog reaches event 101 and retains exact cursor",()=>{
 const page=readLiveEventCatalogPage({events:events.slice(0,100),next_cursor:ids[99]});
 assert.equal(liveEventCatalogPath(page.next_cursor),"/v1/live-events?after="+ids[99]);
 assert.equal(readLiveEventCatalogPage({events:events.slice(100)},page.events).events[0].id,ids[100]);
});
test("duplicate events and invalid cursor cannot silently append",()=>{
 const page=readLiveEventCatalogPage({events:events.slice(0,100),next_cursor:ids[99]});
 assert.throws(()=>readLiveEventCatalogPage({events:[events[99]]},page.events));
 assert.throws(()=>readLiveEventCatalogPage({events:events.slice(0,100),next_cursor:ids[100]}));
 assert.throws(()=>liveEventCatalogPath("invalid"));
 assert.throws(()=>readLiveEventCatalogPage({events:events.slice(0,101)}));
});
test("legacy first page remains compatible",()=>{
 assert.equal(readLiveEventCatalogPage({events:[]}).next_cursor,undefined);
 assert.equal(liveEventCatalogPath(),"/v1/live-events");
});
