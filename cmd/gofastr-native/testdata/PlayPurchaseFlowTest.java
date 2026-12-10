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
    private static final String OTHER = "demo.theme";
    private static final String TOKEN = "test-token";
    private static final String ID = PlayPurchaseVerifier.id("dev.test.app", TOKEN);
    private static final Owned BOUGHT = new Owned(SKU, State.PURCHASED, ID, TOKEN, 1, false);
    private static final Owned PENDING = new Owned(SKU, State.PENDING, ID, "", 0, false);
    private static final Owned INVALID = new Owned(SKU, State.INVALID, "", "", 0, false);

    private static final class FakeClient implements Client {
        final BiConsumer<Code,List<Owned>> updates;
        Consumer<Code> setup, ack;
        BiConsumer<Code,List<Product>> catalog;
        BiConsumer<Code,List<Owned>> owned;
        List<String> asked;
        String acknowledged;
        int ownedQueries, launches, acks, closes;
        FakeClient(BiConsumer<Code,List<Owned>> updates) { this.updates = updates; }
        public void connect(Consumer<Code> reply) { setup = reply; }
        public void products(List<String> ids, BiConsumer<Code,List<Product>> reply) { asked = ids; catalog = reply; }
        public void owned(BiConsumer<Code,List<Owned>> reply) { ownedQueries++; owned = reply; }
        public void acknowledge(String token, Consumer<Code> reply) { acks++; acknowledged = token; ack = reply; }
        public void close() { closes++; }
        Product item(String id) { return new Product(id, "Unlock", "Permanent", "$1.69", () -> { launches++; return Code.OK; }); }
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
    }

    private final List<Result> replies = new ArrayList<>();
    private FakeClient latest;
    private Runnable expire;
    private boolean foreground = true;
    private boolean installed = true;
    private final PlayPurchaseFlow flow = new PlayPurchaseFlow(
            updates -> installed ? (latest = new FakeClient(updates)) : null,
            (millis, callback) -> { expire = callback; return () -> { expire = null; }; },
            () -> foreground);

    private FakeClient run(String op) {
        replies.clear();
        flow.run(op, Arrays.asList(SKU, OTHER), SKU, ID, replies::add);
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
        expect(lookup.asked.equals(Arrays.asList(SKU, OTHER)), "wrong product query");
        lookup.catalog.accept(Code.OK, Arrays.asList(lookup.item("foreign"), lookup.item(SKU), lookup.item(SKU)));
        lookup.catalog.accept(Code.FAILED, Collections.emptyList());
        Result products = result("completed");
        expect(products.products.size() == 1 && products.products.get(0).price.equals("$1.69"), "wrong catalog");
        expect(lookup.closes == 1 && lookup.launches == 0, "lookup started checkout or leaked a client");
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
        pending.updates.accept(Code.OK, Collections.singletonList(new Owned(OTHER, State.PURCHASED, ID, TOKEN, 1, false)));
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
    }

    private void recoveryAndFinish() {
        FakeClient pending = run("purchase");
        pending.setup.accept(Code.OK);
        pending.owned.accept(Code.OK, Collections.singletonList(PENDING));
        expect(result("completed").pending && pending.launches == 0, "pending checkout was replayed");

        FakeClient recovery = run("entitlements");
        recovery.setup.accept(Code.OK);
        recovery.owned.accept(Code.OK, Arrays.asList(PENDING, BOUGHT, BOUGHT));
        expect(result("completed").owned.equals(Collections.singletonList(BOUGHT)), "wrong owned purchases");
        expect(recovery.acks == 0 && recovery.launches == 0, "owned query changed Play state");

        FakeClient illegal = run("finish");
        illegal.setup.accept(Code.OK);
        illegal.owned.accept(Code.OK, Collections.singletonList(PENDING));
        result("failed");
        expect(illegal.acks == 0, "pending purchase was acknowledged");

        FakeClient mismatched = run("finish");
        mismatched.setup.accept(Code.OK);
        mismatched.owned.accept(Code.OK, Collections.singletonList(new Owned(SKU, State.PURCHASED, "other", TOKEN, 1, false)));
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
        retry.owned.accept(Code.OK, Collections.singletonList(new Owned(SKU, State.PURCHASED, ID, TOKEN, 1, true)));
        result("completed");
        expect(retry.acks == 0, "already acknowledged purchase was sent again");
    }

    private void timeoutsAndClose() {
        FakeClient slow = run("purchase");
        slow.checkout();
        expire.run();
        slow.updates.accept(Code.OK, Collections.singletonList(BOUGHT));
        result("failed");
        FakeClient hidden = run("purchase");
        hidden.setup.accept(Code.OK);
        hidden.owned.accept(Code.OK, Collections.emptyList());
        foreground = false;
        hidden.catalog.accept(Code.OK, Collections.singletonList(hidden.item(SKU)));
        expect(hidden.launches == 0, "checkout launched in the background");
        result("failed");
        FakeClient destroyed = run("purchase");
        flow.close();
        destroyed.setup.accept(Code.OK);
        destroyed.updates.accept(Code.OK, Collections.singletonList(BOUGHT));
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
        test.recoveryAndFinish();
        test.timeoutsAndClose();
        signatures();
    }
}
