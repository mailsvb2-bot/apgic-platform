import {test} from "node:test";
import {strict as assert} from "node:assert";
import {consultationPackageBlocked,consultationPackageReadback,requireConsultationPackagePreparation,requireConsultationPackageConfiguration} from "../../../packages/contracts/src/consultation-package.ts";
const a="00000000-0000-4000-8000-000000000001",b="00000000-0000-4000-8000-000000000002",c="00000000-0000-4000-8000-000000000003";
const terms={id:a,product_id:b,product_name:"Пакет",specialist_offer_id:c,service_name:"Консультация",revision:1,session_units:5,validity_days:90,amount_minor:825000,currency:"RUB",created_at:"2026-12-25T13:00:00Z",eligible:true};
const preparation={id:c,identity_id:a,terms,state:"PREPARED",expires_at:"2026-12-25T13:10:00Z",checkout_state:consultationPackageBlocked,order_created:false,service_access:false};
const view={identity_id:a,checkout_state:consultationPackageBlocked,offers:[terms],preparations:[preparation],current_preparations:[preparation]};
test("prepared package is never an order, payment or usable consultation",()=>{
 assert.equal(consultationPackageReadback(200,view,a).preparations[0].terms.amount_minor,825000);
 for(const bad of [{...preparation,order_created:true},{...preparation,service_access:true},{...preparation,checkout_state:"AVAILABLE"},{...preparation,terms:{...terms,amount_minor:-1}},{...preparation,terms:{...terms,session_units:0}}])assert.throws(()=>requireConsultationPackagePreparation(bad,a));
});
test("signed package owner, terms product and unknown/error state remain distinct",()=>{
 assert.throws(()=>consultationPackageReadback(200,view,b),/SESSION_CHANGED/);
 for(const status of [401,403])assert.throws(()=>consultationPackageReadback(status,null,a),/SESSION_CHANGED/);
 assert.throws(()=>consultationPackageReadback(503,null,a),/UNAVAILABLE/);
 const owner={identity_id:a,product_id:b,checkout_state:consultationPackageBlocked,eligible_offers:[],terms};
 assert.equal(requireConsultationPackageConfiguration(owner,b,a).terms?.revision,1);
 assert.throws(()=>requireConsultationPackageConfiguration(owner,c,a));
 assert.throws(()=>requireConsultationPackageConfiguration(owner,b,c),/SESSION_CHANGED/);
});

test("package planning amounts are explicitly configured exact sums, never financial authority",async()=>{
 const {validConsultationPackagePlan,consultationPackagePlanningLabel,requireConsultationPackageTerms}=await import("../../../packages/contracts/src/consultation-package.ts");
 assert.equal(validConsultationPackagePlan([150000,160000,170000,170000,175000],5,825000),true);
 for(const invalid of [[],[825000],[0,160000,170000,170000,325000],[150000,160000,170000,170000,175001],[150000,160000,170000,170000,175000.1]])assert.equal(validConsultationPackagePlan(invalid,5,825000),false);
 assert.match(consultationPackagePlanningLabel(requireConsultationPackageTerms(terms)),/не задан/);
 const planned=requireConsultationPackageTerms({...terms,planned_unit_amounts_minor:[150000,160000,170000,170000,175000]});
 assert.match(consultationPackagePlanningLabel(planned),/не подтверждение оплаты/);
 assert.throws(()=>requireConsultationPackageTerms({...terms,planned_unit_amounts_minor:[1,2,3,4,5]}),/INVALID/);
});

test("bounded history cannot be mistaken for current preparation; independent cursors are exact",async()=>{
 const {consultationPackagePagePath,consultationPackageOfferPrepared,consultationPackageVisiblePreparations}=await import("../../../packages/contracts/src/consultation-package.ts");
 const old=consultationPackageReadback(200,{...view,preparations:[]},a);assert.equal(consultationPackageOfferPrepared(old,b),true);assert.deepEqual(consultationPackageVisiblePreparations(old),[preparation]);
 assert.equal(consultationPackageVisiblePreparations(consultationPackageReadback(200,view,a)).length,1);
 assert.equal(consultationPackagePagePath({offer:a,preparation:c}),`/v1/client/personal/consultation-packages?offer_cursor=${a}&preparation_cursor=${c}`);
 assert.throws(()=>consultationPackagePagePath({offer:"?identity=other"}),/INVALID/);
 for(const invalid of [{...view,current_preparations:[]},{...view,current_preparations:[{...preparation,state:"CANCELLED"}]},{...view,current_preparations:[{...preparation,identity_id:b}]},{...view,next_preparation_cursor:c},{...view,next_offer_cursor:a}])assert.throws(()=>consultationPackageReadback(200,invalid,a));
});

test("owner eligible offer cursor is revision-bound and exact configured option survives offpage",async()=>{
 const {consultationPackageConfigurationPath,consultationPackageConfigurationOptions}=await import("../../../packages/contracts/src/consultation-package.ts");
 const configured={id:c,service_name:terms.service_name,topic_id:"sleep"};
 const offers=Array.from({length:50},(_,i)=>({id:"00000000-0000-4000-8000-"+String(i+100).padStart(12,"0"),service_name:"Offer "+i,topic_id:"sleep"}));
 const revision="a".repeat(64),cursor=offers[49].id;
 const page={identity_id:a,product_id:b,checkout_state:consultationPackageBlocked,eligible_offers:offers,terms,configured_offer:configured,offers_revision:revision,next_offer_cursor:cursor};
 assert.equal(consultationPackageConfigurationOptions(requireConsultationPackageConfiguration(page,b,a)).length,51);
 assert.equal(consultationPackageConfigurationPath("/configuration",cursor,revision),"/configuration?offer_cursor="+cursor+"&offers_revision="+revision);
 assert.throws(()=>consultationPackageConfigurationPath("/configuration",cursor),/INVALID/);
 assert.throws(()=>requireConsultationPackageConfiguration(page,b,a,"b".repeat(64)),/INVALID/);
 assert.throws(()=>requireConsultationPackageConfiguration({...page,configured_offer:undefined},b,a),/INVALID/);
 assert.throws(()=>requireConsultationPackageConfiguration({...page,configured_offer:{...configured,id:b}},b,a),/INVALID/);
 assert.throws(()=>requireConsultationPackageConfiguration({...page,next_offer_cursor:a},b,a),/INVALID/);
 assert.throws(()=>requireConsultationPackageConfiguration({...page,terms:{...terms,eligible:false}},b,a),/INVALID/);
});
