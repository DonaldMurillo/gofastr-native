package dev.gofastr.nativeui;

import java.nio.charset.StandardCharsets;
import java.security.KeyPair;
import java.security.KeyPairGenerator;
import java.security.Signature;
import java.util.*;
import java.util.function.BiConsumer;
import java.util.function.Consumer;

import static dev.gofastr.nativeui.PlayPurchaseFlow.*;

public final class PlayPurchaseFlowTest {
    private static final String SKU = "demo.unlock";
    private static final String COINS = "demo.coins";
    private static final String SUB = "demo.monthly";
    private static final String OTHER = "demo.theme";
    private static final String TOKEN = "test-token";
    private static final String COINS_TOKEN = "test-coins-token";
    private static final String COINS_TOKEN_2 = "test-coins-token-2";
    private static final String SUB_TOKEN = "test-sub-token";
    private static final String ID = PlayPurchaseVerifier.id("dev.test.app", TOKEN);
    private static final String COINS_ID = PlayPurchaseVerifier.id("dev.test.app", COINS_TOKEN);
    private static final String COINS_ID_2 = PlayPurchaseVerifier.id("dev.test.app", COINS_TOKEN_2);
    private static final String SUB_ID = PlayPurchaseVerifier.id("dev.test.app", SUB_TOKEN);
    private static final Owned BOUGHT = new Owned(SKU, ProductType.NON_CONSUMABLE, State.PURCHASED, ID, TOKEN, 1, false, false);
    private static final Owned BOUGHT_ACK = new Owned(SKU, ProductType.NON_CONSUMABLE, State.PURCHASED, ID, TOKEN, 1, true, false);
    private static final Owned PENDING = new Owned(SKU, ProductType.NON_CONSUMABLE, State.PENDING, ID, "", 0, false, false);
    private static final Owned INVALID = new Owned(SKU, ProductType.NON_CONSUMABLE, State.INVALID, "", "", 0, false, false);
    private static final Owned COINS_BOUGHT = new Owned(COINS, ProductType.CONSUMABLE, State.PURCHASED, COINS_ID, COINS_TOKEN, 3, false, false);
    private static final Owned COINS_BOUGHT_2 = new Owned(COINS, ProductType.CONSUMABLE, State.PURCHASED, COINS_ID_2, COINS_TOKEN_2, 4, false, false);
    private static final Owned COINS_LISTENER = new Owned(COINS, null, State.PURCHASED, COINS_ID, COINS_TOKEN, 3, false, false);
    private static final Owned COINS_PENDING = new Owned(COINS, ProductType.CONSUMABLE, State.PENDING, COINS_ID, "", 0, false, false);
    private static final Owned SUB_BOUGHT = new Owned(SUB, ProductType.AUTO_RENEWABLE, State.PURCHASED, SUB_ID, SUB_TOKEN, 2, false, true);
    private static final Owned SUB_CANCELING = new Owned(SUB, ProductType.AUTO_RENEWABLE, State.PURCHASED, SUB_ID, SUB_TOKEN, 2, true, false);
    private static final Owned SUB_LISTENER = new Owned(SUB, null, State.PURCHASED, SUB_ID, SUB_TOKEN, 2, false, true);
    private static final Owned SUB_PENDING = new Owned(SUB, ProductType.AUTO_RENEWABLE, State.PENDING, SUB_ID, "", 0, false, false);
    private static final Owned SUB_INVALID = new Owned(SUB, ProductType.AUTO_RENEWABLE, State.INVALID, "", "", 0, false, false);

    private static final class FakeClient implements Client {
        final BiConsumer<Code,List<Owned>> updates;
        Consumer<Code> setup, ack, consumeReply;
        BiConsumer<Code,List<Product>> catalog;
        BiConsumer<Code,List<Owned>> owned, subs;
        List<String> asked;
        String acknowledged, consumed;
        int ownedQueries, subsQueries, launches, acks, consumes, closes;
        FakeClient(BiConsumer<Code,List<Owned>> updates) { this.updates = updates; }
        public void connect(Consumer<Code> reply) { setup = reply; }
        public void products(List<String> ids, BiConsumer<Code,List<Product>> reply) { asked = ids; catalog = reply; }
        public void owned(String product, BiConsumer<Code,List<Owned>> reply) { ownedQueries++; owned = reply; }
        public void subscriptions(BiConsumer<Code,List<Owned>> reply) { subsQueries++; subs = reply; }
        public void acknowledge(String token, Consumer<Code> reply) { acks++; acknowledged = token; ack = reply; }
        public void consume(String token, Consumer<Code> reply) { consumes++; consumed = token; consumeReply = reply; }
        public void close() { closes++; }
        Product item(String id) { return new Product(id, ProductType.NON_CONSUMABLE, "Unlock", "Permanent", "$1.69", () -> { launches++; return Code.OK; }); }
        Product coinsItem(String id) { return new Product(id, ProductType.CONSUMABLE, "Coins", "100 coins", "$0.99", () -> { launches++; return Code.OK; }); }
        Product subItem(String id) { return new Product(id, ProductType.AUTO_RENEWABLE, "Monthly", "Auto-renewing", "$4.99", () -> { launches++; return Code.OK; }); }
        void checkout() {
            setup.accept(Code.OK);
            setup.accept(Code.OK);
            owned.accept(Code.OK, Collections.emptyList());
            owned.accept(Code.OK, Collections.emptyList());
            catalog.accept(Code.OK, Collections.singletonList(item(SKU)));
            catalog.accept(Code.OK, Collections.singletonList(item(SKU)));
            expect(ownedQueries == 1, "duplicate setup queried ownership");
            expect(launches == 1, "duplicate reply launched checkout");
        }
        void coinsCheckout() {
            setup.accept(Code.OK);
            owned.accept(Code.OK, Collections.emptyList());
            catalog.accept(Code.OK, Collections.singletonList(coinsItem(COINS)));
            expect(ownedQueries == 1 && launches == 1, "consumable checkout did not launch once");
        }
        void subCheckout() {
            setup.accept(Code.OK);
            owned.accept(Code.OK, Collections.emptyList());
            catalog.accept(Code.OK, Collections.singletonList(subItem(SUB)));
            expect(ownedQueries == 1 && launches == 1, "subscription checkout did not launch once");
        }
    }

    private final List<Result> replies = new ArrayList<>();
    private FakeClient latest;
    private Runnable expire;
    private boolean foreground = true;
    private boolean installed = true;
    private final PlayPurchaseFlow flow = new PlayPurchaseFlow(
            updates -> installed ? (latest = new FakeClient(updates)) : null,
            (millis, callback) -> { expire = callback; return () -> { expire = null; }; });

    private FakeClient run(String op) {
        return run(op, Arrays.asList(SKU, COINS, SUB, OTHER), SKU, ID);
    }

    private FakeClient run(String op, List<String> ids, String product, String tx) {
        replies.clear();
        flow.run(op, ids, product, tx, () -> foreground, replies::add);
        return latest;
    }

    private Result result(String status) {
        expect(replies.size() == 1, "expected one terminal reply");
        Result result = replies.get(0);
        expect(status.equals(result.status), "unexpected terminal status " + result.status);
        return result;
    }

    private void providerAndLookup() {
        installed = false;
        run("products");
        result("unsupported");
        installed = true;
        FakeClient unavailable = run("products");
        unavailable.setup.accept(Code.UNAVAILABLE);
        result("unsupported");
        FakeClient lookup = run("products");
        lookup.setup.accept(Code.OK);
        expect(lookup.asked.equals(Arrays.asList(SKU, COINS, SUB, OTHER)), "wrong product query");
        lookup.catalog.accept(Code.OK, Arrays.asList(lookup.item("foreign"), lookup.subItem(SUB), lookup.coinsItem(COINS), lookup.item(SKU), lookup.item(SKU)));
        lookup.catalog.accept(Code.FAILED, Collections.emptyList());
        Result products = result("completed");
        expect(products.products.size() == 3
                && products.products.get(0).id.equals(SKU) && products.products.get(0).type == ProductType.NON_CONSUMABLE && products.products.get(0).price.equals("$1.69")
                && products.products.get(1).id.equals(COINS) && products.products.get(1).type == ProductType.CONSUMABLE && products.products.get(1).price.equals("$0.99")
                && products.products.get(2).id.equals(SUB) && products.products.get(2).type == ProductType.AUTO_RENEWABLE && products.products.get(2).price.equals("$4.99"),
                "wrong mixed catalog");
        expect(lookup.closes == 1 && lookup.launches == 0, "lookup started checkout or leaked a client");

        FakeClient conflict = run("products");
        conflict.setup.accept(Code.OK);
        conflict.catalog.accept(Code.OK, Arrays.asList(conflict.item(SKU), conflict.subItem(SKU)));
        result("failed");
    }

    private void checkoutOutcomes() {
        FakeClient cancelled = run("purchase");
        cancelled.checkout();
        cancelled.updates.accept(Code.CANCELLED, Collections.emptyList());
        cancelled.updates.accept(Code.OK, Collections.singletonList(BOUGHT));
        expect(result("cancelled").purchase == null, "cancelled checkout granted access");

        FakeClient pending = run("purchase");
        pending.setup.accept(Code.OK);
        pending.updates.accept(Code.OK, Collections.singletonList(BOUGHT));
        expect(replies.isEmpty(), "update before launch settled checkout");
        pending.owned.accept(Code.OK, Collections.emptyList());
        pending.catalog.accept(Code.OK, Collections.singletonList(pending.item(SKU)));
        cancelled.updates.accept(Code.CANCELLED, Collections.emptyList());
        pending.updates.accept(Code.OK, Collections.singletonList(new Owned(OTHER, ProductType.NON_CONSUMABLE, State.PURCHASED, ID, TOKEN, 1, false, false)));
        expect(replies.isEmpty(), "unrelated or retired listener settled checkout");
        pending.updates.accept(Code.OK, Arrays.asList(PENDING, PENDING));
        pending.updates.accept(Code.OK, Collections.singletonList(BOUGHT));
        Result wait = result("completed");
        expect(wait.pending && wait.purchase == null && pending.acks == 0, "pending checkout granted access or was acknowledged");

        FakeClient bought = run("purchase");
        bought.checkout();
        bought.updates.accept(Code.OK, Arrays.asList(BOUGHT, BOUGHT));
        bought.updates.accept(Code.OK, Collections.singletonList(BOUGHT));
        expect(replies.isEmpty() && bought.ownedQueries == 2, "checkout did not wait for owned-purchase confirmation");
        bought.owned.accept(Code.OK, Collections.singletonList(BOUGHT));
        expect(result("completed").purchase == BOUGHT && bought.acks == 0, "checkout should report a purchase without acknowledgement");

        FakeClient unowned = run("purchase");
        unowned.checkout();
        unowned.updates.accept(Code.OK, Collections.singletonList(BOUGHT));
        unowned.owned.accept(Code.OK, Collections.emptyList());
        expect(result("failed").purchase == null, "listener alone established ownership");

        FakeClient invalid = run("purchase");
        invalid.checkout();
        invalid.updates.accept(Code.OK, Collections.singletonList(INVALID));
        expect(result("failed").purchase == null, "unverified checkout granted access");

        FakeClient wrongRenewal = run("purchase");
        wrongRenewal.checkout();
        wrongRenewal.updates.accept(Code.OK, Collections.singletonList(new Owned(SKU, null, State.PURCHASED, ID, TOKEN, 1, false, true)));
        expect(result("failed").purchase == null, "auto-renewing update accepted for one-time purchase");
    }

    private void subscriptionCheckout() {
        FakeClient bought = run("purchase", Collections.emptyList(), SUB, "");
        bought.subCheckout();
        bought.updates.accept(Code.OK, Collections.singletonList(SUB_LISTENER));
        expect(replies.isEmpty() && bought.ownedQueries == 2, "subscription checkout did not confirm ownership");
        bought.owned.accept(Code.OK, Collections.singletonList(SUB_BOUGHT));
        Result purchased = result("completed");
        expect(purchased.purchase == SUB_BOUGHT && purchased.purchase.type == ProductType.AUTO_RENEWABLE && bought.acks == 0,
                "subscription checkout returned wrong transaction");

        FakeClient wrongType = run("purchase", Collections.emptyList(), SUB, "");
        wrongType.subCheckout();
        wrongType.updates.accept(Code.OK, Collections.singletonList(SUB_LISTENER));
        wrongType.owned.accept(Code.OK, Collections.singletonList(new Owned(SUB, ProductType.NON_CONSUMABLE, State.PURCHASED, SUB_ID, SUB_TOKEN, 2, false, false)));
        result("failed");

        FakeClient pending = run("purchase", Collections.emptyList(), SUB, "");
        pending.subCheckout();
        pending.updates.accept(Code.OK, Collections.singletonList(new Owned(SUB, null, State.PENDING, SUB_ID, "", 0, false, false)));
        Result wait = result("completed");
        expect(wait.pending && wait.purchase == null && pending.acks == 0, "pending subscription granted access");

        FakeClient cancelled = run("purchase", Collections.emptyList(), SUB, "");
        cancelled.subCheckout();
        cancelled.updates.accept(Code.CANCELLED, Collections.emptyList());
        expect(result("cancelled").purchase == null, "cancelled subscription checkout granted access");

        FakeClient missingOffer = run("purchase", Collections.emptyList(), SUB, "");
        missingOffer.setup.accept(Code.OK);
        missingOffer.owned.accept(Code.OK, Collections.emptyList());
        missingOffer.catalog.accept(Code.OK, Collections.emptyList());
        expect(missingOffer.launches == 0, "missing subscription offer launched checkout");
        result("failed");

        FakeClient invalid = run("purchase", Collections.emptyList(), SUB, "");
        invalid.subCheckout();
        invalid.updates.accept(Code.OK, Collections.singletonList(SUB_INVALID));
        result("failed");
    }

    private void consumableAndUpdates() {
        FakeClient bought = run("purchase", Collections.emptyList(), COINS, "");
        bought.coinsCheckout();
        bought.updates.accept(Code.OK, Collections.singletonList(COINS_LISTENER));
        expect(replies.isEmpty() && bought.ownedQueries == 2, "consumable checkout did not confirm ownership");
        bought.owned.accept(Code.OK, Collections.singletonList(COINS_BOUGHT));
        Result purchased = result("completed");
        expect(purchased.purchase == COINS_BOUGHT && purchased.purchase.type == ProductType.CONSUMABLE
                && bought.consumes == 0 && bought.acks == 0, "consumable checkout consumed or returned wrong transaction");

        FakeClient autoRenewCoins = run("purchase", Collections.emptyList(), COINS, "");
        autoRenewCoins.coinsCheckout();
        autoRenewCoins.updates.accept(Code.OK, Collections.singletonList(new Owned(COINS, null, State.PURCHASED, COINS_ID, COINS_TOKEN, 3, false, true)));
        result("failed");

        FakeClient alreadyOwned = run("purchase", Collections.emptyList(), COINS, "");
        alreadyOwned.setup.accept(Code.OK);
        alreadyOwned.owned.accept(Code.OK, Collections.singletonList(COINS_BOUGHT));
        expect(alreadyOwned.launches == 0, "unconsumed consumable re-launched checkout");
        result("failed");

        FakeClient updates = run("updates");
        updates.setup.accept(Code.OK);
        updates.owned.accept(Code.OK, Arrays.asList(PENDING, BOUGHT, BOUGHT_ACK, COINS_PENDING, COINS_BOUGHT, SUB_PENDING, SUB_BOUGHT, SUB_CANCELING));
        Result unfinished = result("completed");
        expect(unfinished.owned.equals(Arrays.asList(BOUGHT, COINS_BOUGHT, SUB_BOUGHT)),
                "updates did not return exact unfinished set: " + unfinished.owned);
        expect(updates.acks == 0 && updates.consumes == 0, "updates mutated Play state");

        FakeClient pendingFinish = run("finish", Collections.emptyList(), "", COINS_ID);
        pendingFinish.setup.accept(Code.OK);
        pendingFinish.owned.accept(Code.OK, Collections.singletonList(COINS_PENDING));
        result("failed");
        expect(pendingFinish.consumes == 0 && pendingFinish.acks == 0, "pending consumable was consumed");

        FakeClient consume = run("finish", Collections.emptyList(), "", COINS_ID);
        consume.setup.accept(Code.OK);
        consume.owned.accept(Code.OK, Arrays.asList(BOUGHT, COINS_BOUGHT));
        expect(replies.isEmpty() && consume.consumes == 1 && consume.acks == 0 && COINS_TOKEN.equals(consume.consumed),
                "consumable finish did not consume token");
        consume.consumeReply.accept(Code.OK);
        consume.consumeReply.accept(Code.FAILED);
        result("completed");

        FakeClient retryConsume = run("finish", Collections.emptyList(), "", COINS_ID);
        retryConsume.setup.accept(Code.OK);
        retryConsume.owned.accept(Code.OK, Collections.singletonList(BOUGHT));
        result("completed");
        expect(retryConsume.consumes == 0 && retryConsume.acks == 0, "already consumed retry called Play again");

        FakeClient raceNotOwned = run("finish", Collections.emptyList(), "", COINS_ID_2);
        raceNotOwned.setup.accept(Code.OK);
        raceNotOwned.owned.accept(Code.OK, Collections.singletonList(COINS_BOUGHT_2));
        expect(raceNotOwned.consumes == 1 && COINS_TOKEN_2.equals(raceNotOwned.consumed), "second consumable did not consume");
        raceNotOwned.consumeReply.accept(Code.NOT_OWNED);
        result("completed");
    }

    private void recoveryStatusAndFinish() {
        FakeClient pending = run("purchase");
        pending.setup.accept(Code.OK);
        pending.owned.accept(Code.OK, Collections.singletonList(PENDING));
        expect(result("completed").pending && pending.launches == 0, "pending checkout was replayed");

        FakeClient subPending = run("purchase", Collections.emptyList(), SUB, "");
        subPending.setup.accept(Code.OK);
        subPending.owned.accept(Code.OK, Collections.singletonList(SUB_PENDING));
        expect(result("completed").pending && subPending.launches == 0, "pending subscription checkout was replayed");

        FakeClient recovery = run("entitlements");
        recovery.setup.accept(Code.OK);
        recovery.owned.accept(Code.OK, Arrays.asList(PENDING, BOUGHT, BOUGHT, COINS_BOUGHT, SUB_PENDING, SUB_BOUGHT));
        Result entitlements = result("completed");
        expect(entitlements.owned.equals(Arrays.asList(BOUGHT, SUB_BOUGHT)), "wrong mixed owned purchases (consumables must be excluded)");
        expect(recovery.acks == 0 && recovery.consumes == 0 && recovery.launches == 0, "owned query changed Play state");

        FakeClient activeRenewing = run("subscriptionStatus", Collections.emptyList(), SUB, "");
        activeRenewing.setup.accept(Code.OK);
        expect(activeRenewing.subsQueries == 1 && activeRenewing.ownedQueries == 0, "subscriptionStatus did not query SUBS");
        activeRenewing.subs.accept(Code.OK, Arrays.asList(SUB_PENDING, SUB_BOUGHT, SUB_BOUGHT));
        Result statusRenew = result("completed");
        expect(statusRenew.subscriptions != null && statusRenew.subscriptions.size() == 1
                && statusRenew.subscriptions.get(0).autoRenewing
                && statusRenew.subscriptions.get(0).type == ProductType.AUTO_RENEWABLE,
                "wrong renewing subscriptionStatus");

        FakeClient activeNonRenewing = run("subscriptionStatus", Collections.emptyList(), SUB, "");
        activeNonRenewing.setup.accept(Code.OK);
        activeNonRenewing.subs.accept(Code.OK, Collections.singletonList(SUB_CANCELING));
        Result statusNoRenew = result("completed");
        expect(statusNoRenew.subscriptions != null && statusNoRenew.subscriptions.size() == 1
                && !statusNoRenew.subscriptions.get(0).autoRenewing,
                "wrong non-renewing subscriptionStatus");

        FakeClient onlyPending = run("subscriptionStatus", Collections.emptyList(), SUB, "");
        onlyPending.setup.accept(Code.OK);
        onlyPending.subs.accept(Code.OK, Collections.singletonList(SUB_PENDING));
        Result statusPending = result("completed");
        expect(statusPending.subscriptions != null && statusPending.subscriptions.isEmpty(), "pending subscription reported as subscribed");

        FakeClient unownedSub = run("subscriptionStatus", Collections.emptyList(), OTHER, "");
        unownedSub.setup.accept(Code.OK);
        unownedSub.subs.accept(Code.OK, Collections.singletonList(SUB_BOUGHT));
        Result statusEmpty = result("completed");
        expect(statusEmpty.subscriptions != null && statusEmpty.subscriptions.isEmpty(), "unrelated subscription returned");

        FakeClient invalidSub = run("subscriptionStatus", Collections.emptyList(), SUB, "");
        invalidSub.setup.accept(Code.OK);
        invalidSub.subs.accept(Code.OK, Collections.singletonList(SUB_INVALID));
        result("failed");

        FakeClient illegal = run("finish");
        illegal.setup.accept(Code.OK);
        illegal.owned.accept(Code.OK, Collections.singletonList(PENDING));
        result("failed");
        expect(illegal.acks == 0, "pending purchase was acknowledged");

        FakeClient mismatched = run("finish");
        mismatched.setup.accept(Code.OK);
        mismatched.owned.accept(Code.OK, Collections.singletonList(new Owned(SKU, ProductType.NON_CONSUMABLE, State.PURCHASED, "other", TOKEN, 1, false, false)));
        result("failed");
        expect(mismatched.acks == 0, "mismatched purchase was acknowledged");

        FakeClient finish = run("finish");
        finish.setup.accept(Code.OK);
        finish.owned.accept(Code.OK, Collections.singletonList(BOUGHT));
        finish.owned.accept(Code.OK, Collections.singletonList(BOUGHT));
        expect(replies.isEmpty() && finish.acks == 1 && TOKEN.equals(finish.acknowledged), "wrong acknowledgement");
        finish.ack.accept(Code.OK);
        finish.ack.accept(Code.FAILED);
        result("completed");
        FakeClient retry = run("finish");
        retry.setup.accept(Code.OK);
        retry.owned.accept(Code.OK, Collections.singletonList(BOUGHT_ACK));
        result("completed");
        expect(retry.acks == 0, "already acknowledged purchase was sent again");

        FakeClient finishSub = run("finish", Collections.emptyList(), "", SUB_ID);
        finishSub.setup.accept(Code.OK);
        finishSub.owned.accept(Code.OK, Arrays.asList(BOUGHT, SUB_BOUGHT));
        expect(replies.isEmpty() && finishSub.acks == 1 && SUB_TOKEN.equals(finishSub.acknowledged), "subscription acknowledgement did not run");
        finishSub.ack.accept(Code.OK);
        result("completed");

        FakeClient retrySub = run("finish", Collections.emptyList(), "", SUB_ID);
        retrySub.setup.accept(Code.OK);
        retrySub.owned.accept(Code.OK, Collections.singletonList(SUB_CANCELING));
        result("completed");
        expect(retrySub.acks == 0, "already acknowledged subscription was acknowledged again");
    }

    private void reconnectionAndHostStop() {
        // Bounded reconnect on initial connect disconnect
        FakeClient first = run("products");
        first.setup.accept(Code.DISCONNECTED);
        expect(replies.isEmpty() && first.closes == 1 && expire != null, "disconnect did not schedule reconnect");
        expire.run();
        FakeClient second = latest;
        expect(second != first, "reconnect did not open a fresh client");
        second.setup.accept(Code.OK);
        second.catalog.accept(Code.OK, Collections.singletonList(second.item(SKU)));
        expect(result("completed").products.size() == 1 && second.closes == 1, "reconnected products query failed");

        // Second disconnect exceeds bounded reconnect cap
        FakeClient cap1 = run("products");
        cap1.setup.accept(Code.DISCONNECTED);
        expire.run();
        FakeClient cap2 = latest;
        cap2.setup.accept(Code.DISCONNECTED);
        result("failed");
        expect(cap1.closes == 1 && cap2.closes == 1, "double disconnect leaked a client");

        // Reconnect during post-checkout ownership confirmation even after activity paused (foreground=false)
        FakeClient confirm1 = run("purchase");
        confirm1.checkout();
        foreground = false;
        confirm1.updates.accept(Code.OK, Collections.singletonList(BOUGHT));
        confirm1.owned.accept(Code.DISCONNECTED, Collections.emptyList());
        expect(replies.isEmpty() && confirm1.closes == 1 && expire != null, "confirm disconnect did not reconnect");
        expire.run();
        FakeClient confirm2 = latest;
        confirm2.setup.accept(Code.OK);
        confirm2.owned.accept(Code.OK, Collections.singletonList(BOUGHT));
        expect(result("completed").purchase == BOUGHT, "reconnected ownership confirmation failed");
        foreground = true;

        // Reconnect during consume finishes idempotently via NOT_OWNED if Play already consumed
        FakeClient cons1 = run("finish", Collections.emptyList(), "", COINS_ID_2);
        cons1.setup.accept(Code.OK);
        cons1.owned.accept(Code.OK, Collections.singletonList(COINS_BOUGHT_2));
        cons1.consumeReply.accept(Code.DISCONNECTED);
        expect(replies.isEmpty() && cons1.closes == 1 && expire != null, "consume disconnect did not reconnect");
        expire.run();
        FakeClient cons2 = latest;
        cons2.setup.accept(Code.OK);
        expect(cons2.consumes == 1 && COINS_TOKEN_2.equals(cons2.consumed), "reconnected consume did not retry token");
        cons2.consumeReply.accept(Code.NOT_OWNED);
        result("completed");

        // hostStopped cancels an unlaunched purchase immediately and closes the client
        FakeClient preLaunch = run("purchase", Collections.emptyList(), SUB, "");
        preLaunch.setup.accept(Code.OK);
        foreground = false;
        flow.hostStopped();
        expect(preLaunch.closes == 1 && preLaunch.launches == 0, "hostStopped did not close unlaunched purchase");
        result("cancelled");
        preLaunch.owned.accept(Code.OK, Collections.emptyList());
        expect(replies.size() == 1, "cancelled pre-launch purchase settled twice");
        foreground = true;

        // hostStopped does NOT cancel an already-launched checkout
        FakeClient launched = run("purchase", Collections.emptyList(), SUB, "");
        launched.subCheckout();
        foreground = false;
        flow.hostStopped();
        expect(replies.isEmpty() && launched.closes == 0, "hostStopped tore down active Play checkout sheet");
        launched.updates.accept(Code.OK, Collections.singletonList(SUB_LISTENER));
        launched.owned.accept(Code.OK, Collections.singletonList(SUB_BOUGHT));
        expect(result("completed").purchase == SUB_BOUGHT, "launched checkout failed after hostStopped");
        foreground = true;

        // hostStopped does NOT cancel non-purchase operations
        FakeClient nonPurchase = run("updates");
        nonPurchase.setup.accept(Code.OK);
        foreground = false;
        flow.hostStopped();
        expect(replies.isEmpty() && nonPurchase.closes == 0, "hostStopped cancelled non-purchase operation");
        nonPurchase.owned.accept(Code.OK, Collections.emptyList());
        result("completed");
        foreground = true;
    }

    private void timeoutsAndClose() {
        FakeClient slow = run("purchase");
        slow.checkout();
        expire.run();
        slow.updates.accept(Code.OK, Collections.singletonList(BOUGHT));
        result("failed");
        FakeClient hidden = run("purchase", Collections.emptyList(), SUB, "");
        hidden.setup.accept(Code.OK);
        hidden.owned.accept(Code.OK, Collections.emptyList());
        foreground = false;
        hidden.catalog.accept(Code.OK, Collections.singletonList(hidden.subItem(SUB)));
        expect(hidden.launches == 0, "subscription checkout launched in the background");
        result("cancelled");
        foreground = true;
        FakeClient destroyed = run("purchase", Collections.emptyList(), SUB, "");
        flow.close();
        destroyed.setup.accept(Code.OK);
        destroyed.updates.accept(Code.OK, Collections.singletonList(SUB_BOUGHT));
        expect(replies.isEmpty() && destroyed.closes == 1 && expire == null, "destroyed activity received a reply");
    }

    private static void signatures() throws Exception {
        KeyPairGenerator generator = KeyPairGenerator.getInstance("RSA");
        generator.initialize(2048);
        KeyPair key = generator.generateKeyPair();
        String receipt = "{\"productId\":\"demo.unlock\",\"purchaseToken\":\"test-token\"}";
        Signature signer = Signature.getInstance("SHA1withRSA");
        signer.initSign(key.getPrivate());
        signer.update(receipt.getBytes(StandardCharsets.UTF_8));
        byte[] signature = signer.sign();
        expect(PlayPurchaseVerifier.verifies(key.getPublic(), receipt, signature), "valid receipt rejected");
        expect(!PlayPurchaseVerifier.verifies(key.getPublic(), receipt.replace(SKU, OTHER), signature), "tampered receipt accepted");
        expect(!PlayPurchaseVerifier.verifies(generator.generateKeyPair().getPublic(), receipt, signature), "wrong signing key accepted");
        expect(ID.matches("play_[0-9a-f]{64}") && !ID.equals(PlayPurchaseVerifier.id("dev.other.app", TOKEN)), "ID exposes token or ignores package");
    }

    private static void expect(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    public static void main(String[] args) throws Exception {
        PlayPurchaseFlowTest test = new PlayPurchaseFlowTest();
        test.providerAndLookup();
        test.checkoutOutcomes();
        test.subscriptionCheckout();
        test.consumableAndUpdates();
        test.recoveryStatusAndFinish();
        test.reconnectionAndHostStop();
        test.timeoutsAndClose();
        signatures();
    }
}
