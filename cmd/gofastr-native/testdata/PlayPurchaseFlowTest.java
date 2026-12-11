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
    private static final String SUB = "demo.monthly";
    private static final String OTHER = "demo.theme";
    private static final String TOKEN = "test-token";
    private static final String SUB_TOKEN = "test-sub-token";
    private static final String ID = PlayPurchaseVerifier.id("dev.test.app", TOKEN);
    private static final String SUB_ID = PlayPurchaseVerifier.id("dev.test.app", SUB_TOKEN);
    private static final Owned BOUGHT = new Owned(SKU, ProductType.NON_CONSUMABLE, State.PURCHASED, ID, TOKEN, 1, false, false);
    private static final Owned PENDING = new Owned(SKU, ProductType.NON_CONSUMABLE, State.PENDING, ID, "", 0, false, false);
    private static final Owned INVALID = new Owned(SKU, ProductType.NON_CONSUMABLE, State.INVALID, "", "", 0, false, false);
    private static final Owned SUB_BOUGHT = new Owned(SUB, ProductType.AUTO_RENEWABLE, State.PURCHASED, SUB_ID, SUB_TOKEN, 2, false, true);
    private static final Owned SUB_CANCELING = new Owned(SUB, ProductType.AUTO_RENEWABLE, State.PURCHASED, SUB_ID, SUB_TOKEN, 2, true, false);
    private static final Owned SUB_LISTENER = new Owned(SUB, null, State.PURCHASED, SUB_ID, SUB_TOKEN, 2, false, true);
    private static final Owned SUB_PENDING = new Owned(SUB, ProductType.AUTO_RENEWABLE, State.PENDING, SUB_ID, "", 0, false, false);
    private static final Owned SUB_INVALID = new Owned(SUB, ProductType.AUTO_RENEWABLE, State.INVALID, "", "", 0, false, false);

    private static final class FakeClient implements Client {
        final BiConsumer<Code,List<Owned>> updates;
        Consumer<Code> setup, ack;
        BiConsumer<Code,List<Product>> catalog;
        BiConsumer<Code,List<Owned>> owned, subs;
        List<String> asked;
        String acknowledged;
        int ownedQueries, subsQueries, launches, acks, closes;
        FakeClient(BiConsumer<Code,List<Owned>> updates) { this.updates = updates; }
        public void connect(Consumer<Code> reply) { setup = reply; }
        public void products(List<String> ids, BiConsumer<Code,List<Product>> reply) { asked = ids; catalog = reply; }
        public void owned(String product, BiConsumer<Code,List<Owned>> reply) { ownedQueries++; owned = reply; }
        public void subscriptions(BiConsumer<Code,List<Owned>> reply) { subsQueries++; subs = reply; }
        public void acknowledge(String token, Consumer<Code> reply) { acks++; acknowledged = token; ack = reply; }
        public void close() { closes++; }
        Product item(String id) { return new Product(id, ProductType.NON_CONSUMABLE, "Unlock", "Permanent", "$1.69", () -> { launches++; return Code.OK; }); }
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
        return run(op, Arrays.asList(SKU, SUB, OTHER), SKU, ID);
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
        expect(lookup.asked.equals(Arrays.asList(SKU, SUB, OTHER)), "wrong product query");
        lookup.catalog.accept(Code.OK, Arrays.asList(lookup.item("foreign"), lookup.subItem(SUB), lookup.item(SKU), lookup.item(SKU)));
        lookup.catalog.accept(Code.FAILED, Collections.emptyList());
        Result products = result("completed");
        expect(products.products.size() == 2
                && products.products.get(0).id.equals(SKU) && products.products.get(0).type == ProductType.NON_CONSUMABLE && products.products.get(0).price.equals("$1.69")
                && products.products.get(1).id.equals(SUB) && products.products.get(1).type == ProductType.AUTO_RENEWABLE && products.products.get(1).price.equals("$4.99"),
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
        recovery.owned.accept(Code.OK, Arrays.asList(PENDING, BOUGHT, BOUGHT, SUB_PENDING, SUB_BOUGHT));
        Result entitlements = result("completed");
        expect(entitlements.owned.equals(Arrays.asList(BOUGHT, SUB_BOUGHT)), "wrong mixed owned purchases");
        expect(recovery.acks == 0 && recovery.launches == 0, "owned query changed Play state");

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
        retry.owned.accept(Code.OK, Collections.singletonList(new Owned(SKU, ProductType.NON_CONSUMABLE, State.PURCHASED, ID, TOKEN, 1, true, false)));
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
        test.recoveryStatusAndFinish();
        test.timeoutsAndClose();
        signatures();
    }
}
