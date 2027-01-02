package dev.gofastr.nativeui;

import com.android.billingclient.api.*;
import org.json.JSONArray;
import org.json.JSONObject;
import java.nio.charset.StandardCharsets;
import java.security.KeyPair;
import java.security.KeyPairGenerator;
import java.security.Signature;
import java.util.*;

public final class PlayBillingAdapterTest {
    private static final String PACKAGE = "dev.test.billing";
    private static final String UNLOCK = "demo.unlock";
    private static final String COINS = "demo.coins";
    private static final String MONTHLY = "demo.monthly";
    private static final String BROKEN_SUB = "demo.broken";
    private static final String UNOWNED_SUB = "demo.annual";
    private static final String UNKNOWN = "demo.unlisted";
    private static final String INAPP_TOKEN = "secret-inapp-token-value";
    private static final String COINS_TOKEN = "secret-coins-token-value";
    private static final String COINS_TOKEN_2 = "secret-coins-token-value-2";
    private static final String SUB_TOKEN = "secret-sub-token-value";
    private static final String BASE_OFFER_TOKEN = "offer-token-monthly-base";
    private static final String ALT_OFFER_TOKEN = "offer-token-zz-base";
    private static final String PROMO_OFFER_TOKEN = "offer-token-promo";

    private static String sign(KeyPair keys, String receipt) throws Exception {
        Signature signer = Signature.getInstance("SHA1withRSA");
        signer.initSign(keys.getPrivate());
        signer.update(receipt.getBytes(StandardCharsets.UTF_8));
        return java.util.Base64.getEncoder().encodeToString(signer.sign());
    }

    private static ProductDetails inappDetails(String id, String name, String price) {
        ProductDetails.OneTimePurchaseOfferDetails offer =
                new ProductDetails.OneTimePurchaseOfferDetails(price, "inapp-offer", null, null, null);
        return new ProductDetails(PACKAGE, BillingClient.ProductType.INAPP, id, name, "One-time product",
                Collections.singletonList(offer), null);
    }

    private static ProductDetails.SubscriptionOfferDetails subOffer(
            String basePlanId, String offerId, String offerToken,
            ProductDetails.InstallmentPlanDetails installment, ProductDetails.PricingPhase... phases) {
        return new ProductDetails.SubscriptionOfferDetails(
                basePlanId, offerId, offerToken, installment,
                new ProductDetails.PricingPhases(Arrays.asList(phases)));
    }

    private static Purchase signedPurchase(KeyPair keys, String pkg, String productId, String token,
                                           int state, long time, boolean ack, boolean autoRenewing) throws Exception {
        String receipt = "{\"packageName\":\"" + pkg + "\",\"productId\":\"" + productId + "\",\"purchaseToken\":\"" + token + "\"}";
        return new Purchase(pkg, token, state, time, ack, receipt, sign(keys, receipt),
                Collections.singletonList(new Purchase.Product(productId, 1, autoRenewing)));
    }

    private static JSONObject call(IAP iap, JSONObject request) {
        return call(iap, request, () -> true);
    }

    private static JSONObject call(IAP iap, JSONObject request, java.util.function.BooleanSupplier ownsAction) {
        List<JSONObject> replies = new ArrayList<>();
        iap.perform(request, ownsAction, replies::add);
        check(replies.size() == 1, "expected one reply for " + request.optString("operation") + ", got " + replies.size());
        return replies.get(0);
    }

    private static void emit(String tag, JSONObject reply) {
        System.out.println("WIRE|" + tag + "|" + reply.toString());
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    private static void expiredPurchase(GofastrActivity host, Runnable loseAction, ProductDetails product) {
        BillingClient.Stub.reset();
        BillingClient.Stub.subsProducts = Collections.singletonList(product);
        List<Runnable> pendingDetails = new ArrayList<>();
        host.replies.clear();
        BillingClient.Stub.detailsCallback = pendingDetails::add;
        host.purchase(MONTHLY);
        check(pendingDetails.size() == 1 && host.replies.isEmpty(), "expected a pending product details query");
        loseAction.run();
        while (!pendingDetails.isEmpty()) pendingDetails.remove(0).run();
        check(BillingClient.Stub.launchCount == 0, "expired action launched checkout");
        check(host.replies.size() == 1 && "cancelled".equals(host.replies.get(0).optString("status")),
                "expired checkout did not settle as cancelled");
    }

    private static void legacyCatalog(GofastrActivity host, String publicKey, ProductDetails product, Purchase owned) {
        IAP iap = PlayBilling.create(host, publicKey, Collections.singletonList(UNLOCK), Collections.emptyList());
        check(iap != null, "legacy catalog provider unavailable");
        BillingClient.Stub.reset();
        BillingClient.Stub.inappProducts = Collections.singletonList(product);
        BillingClient.Stub.subsDetailsCode = BillingClient.BillingResponseCode.FEATURE_NOT_SUPPORTED;
        BillingClient.Stub.subsQueryCode = BillingClient.BillingResponseCode.FEATURE_NOT_SUPPORTED;

        JSONObject lookup = call(iap, JSON.object("operation", "products", "productIds", new JSONArray(UNLOCK)));
        check("completed".equals(lookup.optString("status")), "legacy lookup failed without SUBS: " + lookup);
        emit("legacy_products", lookup);

        BillingClient.Stub.onLaunch = (client, params) -> {
            BillingClient.Stub.inappPurchases = Collections.singletonList(owned);
            client.listener.onPurchasesUpdated(new BillingResult(BillingClient.BillingResponseCode.OK),
                    Collections.singletonList(owned));
            return new BillingResult(BillingClient.BillingResponseCode.OK);
        };
        JSONObject checkout = call(iap, JSON.object("operation", "purchase", "productId", UNLOCK));
        check("completed".equals(checkout.optString("status")) && BillingClient.Stub.launchCount == 1,
                "legacy checkout failed without SUBS: " + checkout);
        emit("legacy_purchase", checkout);

        JSONObject recovery = call(iap, JSON.object("operation", "entitlements"));
        check("completed".equals(recovery.optString("status")), "legacy recovery failed without SUBS: " + recovery);
        emit("legacy_entitlements", recovery);

        String transaction = PlayPurchaseVerifier.id(PACKAGE, INAPP_TOKEN);
        JSONObject finish = call(iap, JSON.object("operation", "finish", "transactionId", transaction));
        check("completed".equals(finish.optString("status")) && BillingClient.Stub.ackTokens.equals(Collections.singletonList(INAPP_TOKEN)),
                "legacy acknowledgement failed without SUBS: " + finish);
        emit("legacy_finish", finish);

        int connections = BillingClient.Stub.connectCount;
        JSONObject status = call(iap, JSON.object("operation", "subscriptionStatus", "productId", UNLOCK));
        check(BillingClient.Stub.connectCount == connections, "one-time product status connected to Play");
        emit("legacy_sub_status", status);
        check(!BillingClient.Stub.queriedProductTypes.contains(BillingClient.ProductType.SUBS)
                        && !BillingClient.Stub.queriedOwnershipTypes.contains(BillingClient.ProductType.SUBS),
                "legacy catalog queried SUBS");
        iap.close();
    }

    private static void consumablesOnlyCatalog(GofastrActivity host, String publicKey, KeyPair keys) throws Exception {
        IAP iap = PlayBilling.create(host, publicKey, Collections.emptyList(), Collections.emptyList(), Collections.singletonList(COINS));
        check(iap != null, "consumables-only catalog provider unavailable");
        check(PlayBilling.create(host, publicKey, Collections.singletonList(COINS), Collections.emptyList(), Collections.singletonList(COINS)) == null,
                "overlapping catalog accepted");
        check(PlayBilling.create(host, publicKey, Collections.emptyList(), Collections.emptyList(), Collections.emptyList()) == null,
                "empty catalog accepted");

        ProductDetails coinsProduct = inappDetails(COINS, "100 Coins", "$0.99");
        Purchase coinsOwned = signedPurchase(keys, PACKAGE, COINS, COINS_TOKEN,
                Purchase.PurchaseState.PURCHASED, 1700000002000L, false, false);
        Purchase coinsOwned2 = signedPurchase(keys, PACKAGE, COINS, COINS_TOKEN_2,
                Purchase.PurchaseState.PURCHASED, 1700000003000L, false, false);

        BillingClient.Stub.reset();
        BillingClient.Stub.inappProducts = Collections.singletonList(coinsProduct);
        BillingClient.Stub.subsDetailsCode = BillingClient.BillingResponseCode.FEATURE_NOT_SUPPORTED;
        BillingClient.Stub.subsQueryCode = BillingClient.BillingResponseCode.FEATURE_NOT_SUPPORTED;

        // Entitlements returns empty without connecting for consumables-only catalog
        JSONObject emptyEnt = call(iap, JSON.object("operation", "entitlements"));
        check(BillingClient.Stub.connectCount == 0, "consumables-only entitlements connected to Play");
        emit("consumables_only_entitlements", emptyEnt);

        // Purchase consumable
        BillingClient.Stub.onLaunch = (client, params) -> {
            BillingClient.Stub.inappPurchases = Collections.singletonList(coinsOwned);
            client.listener.onPurchasesUpdated(new BillingResult(BillingClient.BillingResponseCode.OK),
                    Collections.singletonList(coinsOwned));
            return new BillingResult(BillingClient.BillingResponseCode.OK);
        };
        JSONObject bought = call(iap, JSON.object("operation", "purchase", "productId", COINS));
        check(BillingClient.Stub.autoReconnectCount >= 1, "enableAutoServiceReconnection not enabled");
        emit("consumable_purchase", bought);

        // Unconsumed consumable appears in updates
        JSONObject updatesBefore = call(iap, JSON.object("operation", "updates"));
        emit("consumable_updates_before", updatesBefore);

        // Finish consumes token (does not acknowledge)
        String coinsTxId = PlayPurchaseVerifier.id(PACKAGE, COINS_TOKEN);
        JSONObject finishCons = call(iap, JSON.object("operation", "finish", "transactionId", coinsTxId));
        check(BillingClient.Stub.consumedTokens.equals(Collections.singletonList(COINS_TOKEN))
                && BillingClient.Stub.ackTokens.isEmpty(), "consumable finish did not consume: " + BillingClient.Stub.consumedTokens);
        emit("consumable_finish", finishCons);

        // After Play removes consumed purchase, retry finish is idempotent and updates is empty
        BillingClient.Stub.inappPurchases = Collections.emptyList();
        BillingClient.Stub.consumedTokens.clear();
        JSONObject finishConsRetry = call(iap, JSON.object("operation", "finish", "transactionId", coinsTxId));
        check(BillingClient.Stub.consumedTokens.isEmpty(), "idempotent consumable finish called consumeAsync again");
        emit("consumable_finish_idempotent", finishConsRetry);

        JSONObject updatesAfter = call(iap, JSON.object("operation", "updates"));
        emit("consumable_updates_after", updatesAfter);

        // Repurchase consumable succeeds with a new token and ITEM_NOT_OWNED on consume is idempotent
        BillingClient.Stub.onLaunch = (client, params) -> {
            BillingClient.Stub.inappPurchases = Collections.singletonList(coinsOwned2);
            client.listener.onPurchasesUpdated(new BillingResult(BillingClient.BillingResponseCode.OK),
                    Collections.singletonList(coinsOwned2));
            return new BillingResult(BillingClient.BillingResponseCode.OK);
        };
        JSONObject rebought = call(iap, JSON.object("operation", "purchase", "productId", COINS));
        emit("consumable_repurchase", rebought);

        String coinsTxId2 = PlayPurchaseVerifier.id(PACKAGE, COINS_TOKEN_2);
        BillingClient.Stub.consumeCode = BillingClient.BillingResponseCode.ITEM_NOT_OWNED;
        JSONObject finishNotOwned = call(iap, JSON.object("operation", "finish", "transactionId", coinsTxId2));
        emit("consumable_finish_not_owned", finishNotOwned);

        check(!BillingClient.Stub.queriedProductTypes.contains(BillingClient.ProductType.SUBS)
                        && !BillingClient.Stub.queriedOwnershipTypes.contains(BillingClient.ProductType.SUBS),
                "consumables-only catalog queried SUBS");
        iap.close();
    }

    public static void main(String[] args) throws Exception {
        KeyPairGenerator generator = KeyPairGenerator.getInstance("RSA");
        generator.initialize(2048);
        KeyPair keys = generator.generateKeyPair();
        String pubKey = java.util.Base64.getEncoder().encodeToString(keys.getPublic().getEncoded());

        GofastrActivity host = new GofastrActivity(PACKAGE);
        IAP iap = PlayBilling.create(host, pubKey, Collections.singletonList(UNLOCK),
                Arrays.asList(MONTHLY, BROKEN_SUB, UNOWNED_SUB), Collections.singletonList(COINS));
        check(iap != null, "PlayBilling.create returned null");
        host.services = new Services(host, iap);
        check(iap.operations().equals(Arrays.asList("products", "purchase", "entitlements", "updates", "subscriptionStatus", "finish")),
                "unexpected operations: " + iap.operations());

        // 1. Products lookup across INAPP (nonConsumable + consumable) + SUBS
        ProductDetails unlockProduct = inappDetails(UNLOCK, "Unlock Pro", "$2.99");
        ProductDetails coinsProduct = inappDetails(COINS, "100 Coins", "$0.99");
        ProductDetails monthlyProduct = new ProductDetails(
                PACKAGE, BillingClient.ProductType.SUBS, MONTHLY, "Monthly Plan", "Recurring monthly access", null,
                Arrays.asList(
                        subOffer("a-monthly", "free-trial", PROMO_OFFER_TOKEN, null,
                                new ProductDetails.PricingPhase(ProductDetails.RecurrenceMode.NON_RECURRING, "$0.00"),
                                new ProductDetails.PricingPhase(ProductDetails.RecurrenceMode.INFINITE_RECURRING, "$4.99")),
                        subOffer("0-prepaid", null, "prepaid-token", null,
                                new ProductDetails.PricingPhase(ProductDetails.RecurrenceMode.NON_RECURRING, "$4.99")),
                        subOffer("0-installment", null, "installment-token", new ProductDetails.InstallmentPlanDetails(),
                                new ProductDetails.PricingPhase(ProductDetails.RecurrenceMode.INFINITE_RECURRING, "$4.99")),
                        subOffer("z-monthly", null, ALT_OFFER_TOKEN, null,
                                new ProductDetails.PricingPhase(ProductDetails.RecurrenceMode.INFINITE_RECURRING, "$9.99")),
                        subOffer("b-monthly", null, BASE_OFFER_TOKEN, null,
                                new ProductDetails.PricingPhase(ProductDetails.RecurrenceMode.INFINITE_RECURRING, "$4.99"))
                ));
        ProductDetails brokenSub = new ProductDetails(
                PACKAGE, BillingClient.ProductType.SUBS, BROKEN_SUB, "Broken Plan", "No valid offer", null,
                Arrays.asList(
                        subOffer("base", null, "", null,
                                new ProductDetails.PricingPhase(ProductDetails.RecurrenceMode.INFINITE_RECURRING, "$1.99")),
                        subOffer("base2", null, null, null,
                                new ProductDetails.PricingPhase(ProductDetails.RecurrenceMode.INFINITE_RECURRING, "$1.99"))));
        ProductDetails emptySub = new ProductDetails(
                PACKAGE, BillingClient.ProductType.SUBS, UNOWNED_SUB, "Empty Plan", "Empty offers", null, null);

        if (args.length > 0 && "expired".equals(args[0])) {
            expiredPurchase(host, () -> { host.pause(); host.resume(); }, monthlyProduct);
            expiredPurchase(host, () -> host.current = new GofastrActivity.Frame(), monthlyProduct);
            expiredPurchase(host, () -> host.current.instance = "reopened", monthlyProduct);

            // hostStopped immediately cancels an unlaunched purchase and ends its BillingClient connection
            BillingClient.Stub.reset();
            BillingClient.Stub.subsProducts = Collections.singletonList(monthlyProduct);
            List<Runnable> pendingDetails = new ArrayList<>();
            host.replies.clear();
            BillingClient.Stub.detailsCallback = pendingDetails::add;
            host.purchase(MONTHLY);
            check(pendingDetails.size() == 1 && host.replies.isEmpty() && BillingClient.Stub.endCount == 0,
                    "expected pending unlaunched purchase");
            host.pause();
            iap.hostStopped();
            check(BillingClient.Stub.endCount == 1 && BillingClient.Stub.launchCount == 0
                    && host.replies.size() == 1 && "cancelled".equals(host.replies.get(0).optString("status")),
                    "hostStopped did not immediately cancel and tear down unlaunched purchase");
            while (!pendingDetails.isEmpty()) pendingDetails.remove(0).run();
            check(host.replies.size() == 1, "cancelled purchase settled twice after late details callback");
            host.resume();

            BillingClient.Stub.reset();
            host.replies.clear();
            host.pause();
            host.resume();
            host.deferredPurchase(MONTHLY);
            check(host.current.deferredResponse == null && host.current.deferredReply == null, "deferred reply was retained");
            check(host.replies.size() == 1 && "cancelled".equals(host.replies.get(0).optString("status"))
                            && BillingClient.Stub.connectCount == 0 && BillingClient.Stub.launchCount == 0,
                    "deferred purchase gained foreground authorization on resume");
            return;
        }
        if (args.length > 0 && "legacy".equals(args[0])) {
            legacyCatalog(host, pubKey, unlockProduct, signedPurchase(keys, PACKAGE, UNLOCK, INAPP_TOKEN,
                    Purchase.PurchaseState.PURCHASED, 1700000000000L, false, false));
            return;
        }
        if (args.length > 0 && "consumables".equals(args[0])) {
            consumablesOnlyCatalog(host, pubKey, keys);
            return;
        }

        BillingClient.Stub.reset();
        BillingClient.Stub.inappProducts = Arrays.asList(unlockProduct, coinsProduct);
        BillingClient.Stub.subsProducts = Arrays.asList(monthlyProduct, brokenSub, emptySub);
        JSONObject productsReply = call(iap, JSON.object("operation", "products",
                "productIds", new JSONArray(UNLOCK, COINS, MONTHLY, BROKEN_SUB, UNOWNED_SUB, UNKNOWN)));
        check(BillingClient.Stub.queriedProductTypes.equals(Arrays.asList(BillingClient.ProductType.INAPP, BillingClient.ProductType.SUBS)),
                "products did not query both INAPP and SUBS: " + BillingClient.Stub.queriedProductTypes);
        emit("products", productsReply);

        // Reconnect on SERVICE_DISCONNECTED during connect
        BillingClient.Stub.reset();
        BillingClient.Stub.inappProducts = Collections.singletonList(unlockProduct);
        BillingClient.Stub.disconnectOnceOnConnect = true;
        List<JSONObject> reconnectReplies = new ArrayList<>();
        iap.perform(JSON.object("operation", "products", "productIds", new JSONArray(UNLOCK)), () -> true, reconnectReplies::add);
        check(reconnectReplies.isEmpty() && BillingClient.Stub.connectCount == 1 && BillingClient.Stub.endCount == 1,
                "SERVICE_DISCONNECTED did not close client and schedule reconnect");
        host.main.drainDelayed();
        check(reconnectReplies.size() == 1 && BillingClient.Stub.connectCount == 2 && BillingClient.Stub.endCount == 2,
                "reconnect did not complete products query");
        emit("products_reconnected", reconnectReplies.get(0));

        BillingClient.Stub.reset();
        BillingClient.Stub.inappProducts = Collections.singletonList(unlockProduct);
        BillingClient.Stub.subsDetailsCode = BillingClient.BillingResponseCode.ERROR;
        emit("products_inapp_only", call(iap, JSON.object("operation", "products", "productIds", new JSONArray(UNLOCK))));
        emit("products_subs_failed", call(iap, JSON.object("operation", "products", "productIds", new JSONArray(UNLOCK, MONTHLY))));

        // 2. Purchase SUBS -> verifies deterministic offerToken attached + RSA verified + ownership confirmed
        Purchase subPurchased = signedPurchase(keys, PACKAGE, MONTHLY, SUB_TOKEN,
                Purchase.PurchaseState.PURCHASED, 1700000001000L, false, true);
        BillingClient.Stub.reset();
        BillingClient.Stub.inappProducts = Collections.singletonList(unlockProduct);
        BillingClient.Stub.subsProducts = Collections.singletonList(monthlyProduct);
        BillingClient.Stub.inappQueryCode = BillingClient.BillingResponseCode.FEATURE_NOT_SUPPORTED;
        BillingClient[] launched = {null};
        BillingClient.Stub.onLaunch = (client, params) -> {
            check(params.productDetailsParamsList.size() == 1, "expected 1 ProductDetailsParams");
            BillingFlowParams.ProductDetailsParams pdp = params.productDetailsParamsList.get(0);
            check(MONTHLY.equals(pdp.productDetails.getProductId()), "wrong launched product");
            check(BASE_OFFER_TOKEN.equals(pdp.offerToken), "wrong offerToken attached: " + pdp.offerToken);
            launched[0] = client;
            return new BillingResult(BillingClient.BillingResponseCode.OK);
        };
        host.purchase(MONTHLY);
        check(launched[0] != null && host.replies.isEmpty(), "expected an active subscription checkout");
        host.pause();
        iap.hostStopped();
        BillingClient.Stub.subsPurchases = Collections.singletonList(subPurchased);
        launched[0].listener.onPurchasesUpdated(new BillingResult(BillingClient.BillingResponseCode.OK),
                Collections.singletonList(subPurchased));
        host.resume();
        check(host.replies.size() == 1, "launched checkout did not settle after pause/hostStopped");
        emit("purchase_sub", host.replies.get(0));

        // 3. Purchase SUBS -> PENDING outcome
        Purchase subPending = signedPurchase(keys, PACKAGE, MONTHLY, SUB_TOKEN,
                Purchase.PurchaseState.PENDING, 0L, false, false);
        BillingClient.Stub.reset();
        BillingClient.Stub.subsProducts = Collections.singletonList(monthlyProduct);
        BillingClient.Stub.onLaunch = (client, params) -> {
            client.listener.onPurchasesUpdated(new BillingResult(BillingClient.BillingResponseCode.OK),
                    Collections.singletonList(subPending));
            return new BillingResult(BillingClient.BillingResponseCode.OK);
        };
        JSONObject subPendingReply = call(iap, JSON.object("operation", "purchase", "productId", MONTHLY));
        emit("purchase_sub_pending", subPendingReply);

        // 4. Purchase SUBS -> USER_CANCELED outcome
        BillingClient.Stub.reset();
        BillingClient.Stub.subsProducts = Collections.singletonList(monthlyProduct);
        BillingClient.Stub.onLaunch = (client, params) -> {
            client.listener.onPurchasesUpdated(new BillingResult(BillingClient.BillingResponseCode.USER_CANCELED),
                    Collections.emptyList());
            return new BillingResult(BillingClient.BillingResponseCode.OK);
        };
        JSONObject subCancelledReply = call(iap, JSON.object("operation", "purchase", "productId", MONTHLY));
        emit("purchase_sub_cancelled", subCancelledReply);

        // 5. Purchase SUBS with missing offer token fails cleanly without launching billing flow
        BillingClient.Stub.reset();
        BillingClient.Stub.subsProducts = Collections.singletonList(brokenSub);
        JSONObject brokenSubReply = call(iap, JSON.object("operation", "purchase", "productId", BROKEN_SUB));
        check("failed".equals(brokenSubReply.optString("status")) && BillingClient.Stub.launchCount == 0,
                "broken subscription offer launched checkout: " + brokenSubReply);

        // 6. Purchase SUBS with invalid RSA signature rejected
        Purchase badSigSub = new Purchase(PACKAGE, SUB_TOKEN, Purchase.PurchaseState.PURCHASED, 1700000001000L, false,
                "{\"productId\":\"demo.monthly\"}",
                java.util.Base64.getEncoder().encodeToString(new byte[256]),
                Collections.singletonList(new Purchase.Product(MONTHLY, 1, true)));
        BillingClient.Stub.reset();
        BillingClient.Stub.subsProducts = Collections.singletonList(monthlyProduct);
        BillingClient.Stub.onLaunch = (client, params) -> {
            client.listener.onPurchasesUpdated(new BillingResult(BillingClient.BillingResponseCode.OK),
                    Collections.singletonList(badSigSub));
            return new BillingResult(BillingClient.BillingResponseCode.OK);
        };
        JSONObject badSigReply = call(iap, JSON.object("operation", "purchase", "productId", MONTHLY));
        check("failed".equals(badSigReply.optString("status")), "invalid RSA signature accepted: " + badSigReply);

        // An action started in the background cannot launch checkout.
        host.pause();
        BillingClient.Stub.reset();
        BillingClient.Stub.subsProducts = Collections.singletonList(monthlyProduct);
        host.replies.clear();
        host.purchase(MONTHLY);
        check(host.replies.size() == 1 && "cancelled".equals(host.replies.get(0).optString("status"))
                        && BillingClient.Stub.connectCount == 0 && BillingClient.Stub.launchCount == 0,
                "backgrounded subscription checkout reached Play");
        host.resume();

        // 8. Entitlements merges verified INAPP (nonConsumable only) + SUBS and filters consumables, unlisted, and pending
        Purchase inappPurchased = signedPurchase(keys, PACKAGE, UNLOCK, INAPP_TOKEN,
                Purchase.PurchaseState.PURCHASED, 1700000000000L, true, false);
        Purchase coinsPurchased = signedPurchase(keys, PACKAGE, COINS, COINS_TOKEN,
                Purchase.PurchaseState.PURCHASED, 1700000002000L, false, false);
        Purchase unlistedPurchase = signedPurchase(keys, PACKAGE, UNKNOWN, "unlisted-token",
                Purchase.PurchaseState.PURCHASED, 1700000000500L, true, false);
        BillingClient.Stub.reset();
        BillingClient.Stub.inappPurchases = Arrays.asList(inappPurchased, coinsPurchased, unlistedPurchase);
        BillingClient.Stub.subsPurchases = Arrays.asList(subPurchased, subPending);
        JSONObject entitlementsReply = call(iap, JSON.object("operation", "entitlements"));
        emit("entitlements", entitlementsReply);

        // 8b. Updates returns unconsumed consumables + unacknowledged subscriptions/non-consumables, excluding acknowledged and pending
        JSONObject updatesReply = call(iap, JSON.object("operation", "updates"));
        emit("updates_mixed", updatesReply);

        // 9. Entitlements rejects wrong-package SUBS purchase
        Purchase wrongPkgSub = signedPurchase(keys, "dev.other.pkg", MONTHLY, SUB_TOKEN,
                Purchase.PurchaseState.PURCHASED, 1700000001000L, false, true);
        BillingClient.Stub.reset();
        BillingClient.Stub.inappPurchases = Collections.singletonList(inappPurchased);
        BillingClient.Stub.subsPurchases = Collections.singletonList(wrongPkgSub);
        JSONObject wrongPkgReply = call(iap, JSON.object("operation", "entitlements"));
        check("failed".equals(wrongPkgReply.optString("status")), "wrong-package purchase accepted: " + wrongPkgReply);

        // 10. subscriptionStatus: active autoRenewing=true, active autoRenewing=false, pending, unowned, unknown
        BillingClient.Stub.reset();
        BillingClient.Stub.subsPurchases = Collections.singletonList(subPurchased);
        emit("sub_status_renewing", call(iap, JSON.object("operation", "subscriptionStatus", "productId", MONTHLY)));

        Purchase subNotRenewing = signedPurchase(keys, PACKAGE, MONTHLY, SUB_TOKEN,
                Purchase.PurchaseState.PURCHASED, 1700000001000L, true, false);
        BillingClient.Stub.reset();
        BillingClient.Stub.subsPurchases = Collections.singletonList(subNotRenewing);
        emit("sub_status_nonrenewing", call(iap, JSON.object("operation", "subscriptionStatus", "productId", MONTHLY)));

        BillingClient.Stub.reset();
        BillingClient.Stub.subsPurchases = Collections.singletonList(subPending);
        emit("sub_status_pending", call(iap, JSON.object("operation", "subscriptionStatus", "productId", MONTHLY)));

        BillingClient.Stub.reset();
        BillingClient.Stub.subsPurchases = Collections.singletonList(subPurchased);
        emit("sub_status_unowned", call(iap, JSON.object("operation", "subscriptionStatus", "productId", UNOWNED_SUB)));

        BillingClient.Stub.reset();
        JSONObject unknownSubReply = call(iap, JSON.object("operation", "subscriptionStatus", "productId", UNKNOWN));
        check(BillingClient.Stub.connectCount == 0, "unknown subscriptionStatus connected to Play");
        emit("sub_status_unknown", unknownSubReply);

        // 11. finish acknowledges unacknowledged SUBS purchase once and is idempotent when already acknowledged
        String subTxId = PlayPurchaseVerifier.id(PACKAGE, SUB_TOKEN);
        BillingClient.Stub.reset();
        BillingClient.Stub.inappPurchases = Collections.singletonList(inappPurchased);
        BillingClient.Stub.subsPurchases = Collections.singletonList(subPurchased);
        JSONObject finishReply = call(iap, JSON.object("operation", "finish", "transactionId", subTxId));
        check(BillingClient.Stub.ackTokens.equals(Collections.singletonList(SUB_TOKEN)),
                "wrong acknowledged token: " + BillingClient.Stub.ackTokens);
        emit("finish_sub", finishReply);

        BillingClient.Stub.reset();
        BillingClient.Stub.subsPurchases = Collections.singletonList(subNotRenewing);
        JSONObject finishAgainReply = call(iap, JSON.object("operation", "finish", "transactionId", subTxId));
        check(BillingClient.Stub.ackTokens.isEmpty(), "already acknowledged SUBS was re-acknowledged");
        emit("finish_sub_idempotent", finishAgainReply);

        // 11b. Fail-closed entitlements merge: failing either INAPP or SUBS query fails the whole call.
        BillingClient.Stub.reset();
        BillingClient.Stub.inappQueryCode = BillingClient.BillingResponseCode.ERROR;
        BillingClient.Stub.subsPurchases = Collections.singletonList(subPurchased);
        emit("entitlements_inapp_failed", call(iap, JSON.object("operation", "entitlements")));

        BillingClient.Stub.reset();
        BillingClient.Stub.inappPurchases = Collections.singletonList(inappPurchased);
        BillingClient.Stub.subsQueryCode = BillingClient.BillingResponseCode.ERROR;
        emit("entitlements_subs_failed", call(iap, JSON.object("operation", "entitlements")));

        // 11c. Non-admitted / deferred purchase returns cancelled without connecting or launching Play checkout.
        BillingClient.Stub.reset();
        BillingClient.Stub.subsProducts = Collections.singletonList(monthlyProduct);
        List<JSONObject> unAdmittedReplies = new ArrayList<>();
        iap.perform(JSON.object("operation", "purchase", "productId", MONTHLY), unAdmittedReplies::add);
        check(unAdmittedReplies.size() == 1, "expected immediate cancelled reply for non-admitted purchase");
        check(BillingClient.Stub.connectCount == 0 && BillingClient.Stub.launchCount == 0,
                "non-admitted purchase connected or launched Play Billing");
        emit("purchase_unadmitted", unAdmittedReplies.get(0));

        // Non-purchase operations (entitlements) remain allowed when admittedAction is false.
        BillingClient.Stub.reset();
        BillingClient.Stub.subsPurchases = Collections.singletonList(subPurchased);
        List<JSONObject> nonPurchaseReplies = new ArrayList<>();
        iap.perform(JSON.object("operation", "entitlements"), () -> false, nonPurchaseReplies::add);
        check(nonPurchaseReplies.size() == 1 && "completed".equals(nonPurchaseReplies.get(0).optString("status")),
                "entitlements should succeed without admittedAction");

        // 12. Close tears down active subscription checkout without delivering late callback
        BillingClient.Stub.reset();
        BillingClient.Stub.subsProducts = Collections.singletonList(monthlyProduct);
        BillingClient[] activeClient = {null};
        BillingClient.Stub.onLaunch = (client, params) -> {
            activeClient[0] = client;
            return new BillingResult(BillingClient.BillingResponseCode.OK);
        };
        List<JSONObject> closedReplies = new ArrayList<>();
        iap.perform(JSON.object("operation", "purchase", "productId", MONTHLY), () -> true, closedReplies::add);
        check(activeClient[0] != null && closedReplies.isEmpty(), "expected in-flight checkout");
        iap.close();
        check(BillingClient.Stub.endCount >= 1, "close did not end billing connection");
        activeClient[0].listener.onPurchasesUpdated(new BillingResult(BillingClient.BillingResponseCode.OK),
                Collections.singletonList(subPurchased));
        check(closedReplies.isEmpty(), "closed adapter delivered late checkout reply");
    }
}
