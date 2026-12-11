package dev.gofastr.nativeui;

import java.util.*;
import java.util.function.BiConsumer;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;
import java.util.function.Supplier;

/** Serializes Play work on the activity's main thread. Each task owns its client and listeners. */
final class PlayPurchaseFlow {
    enum Code { OK, CANCELLED, UNAVAILABLE, ALREADY_OWNED, FAILED }
    enum State { PENDING, PURCHASED, INVALID }
    enum ProductType {
        NON_CONSUMABLE("nonConsumable"),
        AUTO_RENEWABLE("autoRenewable");
        final String wire;
        ProductType(String wire) { this.wire = wire; }
    }

    interface Client {
        void connect(Consumer<Code> reply);
        void products(List<String> ids, BiConsumer<Code,List<Product>> reply);
        void owned(String product, BiConsumer<Code,List<Owned>> reply);
        void subscriptions(BiConsumer<Code,List<Owned>> reply);
        void acknowledge(String token, Consumer<Code> reply);
        void close();
    }

    interface Factory { Client open(BiConsumer<Code,List<Owned>> updates); }
    interface Timer { Runnable schedule(long millis, Runnable callback); }

    static final class Product {
        final String id, name, description, price;
        final ProductType type;
        final Supplier<Code> launch;
        Product(String id, ProductType type, String name, String description, String price, Supplier<Code> launch) {
            this.id=id; this.type=type; this.name=name; this.description=description; this.price=price; this.launch=launch;
        }
    }

    static final class Owned {
        final String product, id, token;
        final ProductType type;
        final State state;
        final long time;
        final boolean acknowledged;
        final boolean autoRenewing;
        Owned(String product, ProductType type, State state, String id, String token, long time, boolean acknowledged, boolean autoRenewing) {
            this.product=product; this.type=type; this.state=state; this.id=id; this.token=token;
            this.time=time; this.acknowledged=acknowledged; this.autoRenewing=autoRenewing;
        }
    }

    static final class Result {
        final String status, message;
        final List<Product> products;
        final List<Owned> owned;
        final List<Owned> subscriptions;
        final Owned purchase;
        final boolean pending;
        Result(String status, String message, List<Product> products, List<Owned> owned,
               List<Owned> subscriptions, Owned purchase, boolean pending) {
            this.status=status; this.message=message; this.products=products; this.owned=owned;
            this.subscriptions=subscriptions; this.purchase=purchase; this.pending=pending;
        }
    }

    private static final String RECOVER = "Check owned purchases before trying again.";
    private final Factory factory;
    private final Timer timer;
    private Task active;
    private boolean closed;

    PlayPurchaseFlow(Factory factory, Timer timer) {
        this.factory=factory; this.timer=timer;
    }

    void run(String op, List<String> ids, String product, String transaction, BooleanSupplier ownsAction, Consumer<Result> reply) {
        if (closed || active != null) { reply.accept(status("failed", "The purchase service is busy.")); return; }
        Task task = new Task(op, product, reply);
        active = task;
        safely(task, () -> {
            task.client = factory.open((code, records) -> safely(task, () -> updated(task, code, records)));
            if (task.client == null) { failure(task, Code.UNAVAILABLE); return; }
            deadline(task, 30_000);
            task.client.connect(once(task, code -> {
                if (code != Code.OK) { failure(task, code); return; }
                switch (op) {
                    case "products":
                        task.client.products(ids, once(task, (result, products) -> {
                            if (result != Code.OK) { failure(task, result); return; }
                            Map<String,Product> selected = new HashMap<>();
                            for (Product item : products) {
                                if (!ids.contains(item.id) || item.type == null) continue;
                                Product existing = selected.putIfAbsent(item.id, item);
                                if (existing != null && existing.type != item.type) {
                                    failure(task, Code.FAILED);
                                    return;
                                }
                            }
                            List<Product> ordered = new ArrayList<>();
                            for (String id : ids) if (selected.containsKey(id)) ordered.add(selected.get(id));
                            finish(task, new Result("completed", "", ordered, null, null, null, false));
                        }));
                        break;
                    case "purchase":
                        task.client.owned(product, once(task, (result, records) -> prepareCheckout(task, result, records, ownsAction)));
                        break;
                    case "entitlements":
                    case "finish":
                        task.client.owned("", once(task, (result, records) -> reconcile(task, op, transaction, result, records)));
                        break;
                    case "subscriptionStatus":
                        task.client.subscriptions(once(task, (result, records) -> reconcileSubscriptions(task, result, records)));
                        break;
                    default:
                        failure(task, Code.UNAVAILABLE);
                }
            }));
        });
    }

    private void prepareCheckout(Task task, Code code, List<Owned> records, BooleanSupplier ownsAction) {
        if (code != Code.OK) { failure(task, code); return; }
        for (Owned item : records) {
            if (!task.product.equals(item.product)) continue;
            if (item.state == State.PENDING) bought(task, item);
            else failure(task, item.state == State.PURCHASED ? Code.ALREADY_OWNED : Code.FAILED);
            return;
        }
        task.client.products(Collections.singletonList(task.product),
                once(task, (result, products) -> launch(task, result, products, ownsAction)));
    }

    private void reconcile(Task task, String op, String transaction, Code code, List<Owned> records) {
        if (code != Code.OK) { failure(task, code); return; }
        Map<String,Owned> purchased = new LinkedHashMap<>();
        for (Owned item : records) {
            if (item.state == State.INVALID) { failure(task, Code.FAILED); return; }
            if (item.state == State.PURCHASED) {
                if (item.type == null) { failure(task, Code.FAILED); return; }
                Owned previous = purchased.putIfAbsent(item.id, item);
                if (previous != null && (previous.type != item.type || !previous.product.equals(item.product))) {
                    failure(task, Code.FAILED);
                    return;
                }
            }
        }
        if (op.equals("entitlements")) {
            finish(task, new Result("completed", "", null, new ArrayList<>(purchased.values()), null, null, false));
            return;
        }
        Owned item = purchased.get(transaction);
        if (item == null) { finish(task, status("failed", "Play did not return a matching completed purchase.")); return; }
        if (item.acknowledged) { finish(task, status("completed", "")); return; }
        task.client.acknowledge(item.token, once(task, result -> {
            if (result == Code.OK) finish(task, status("completed", ""));
            else failure(task, result);
        }));
    }

    private void reconcileSubscriptions(Task task, Code code, List<Owned> records) {
        if (code != Code.OK) { failure(task, code); return; }
        Map<String,Owned> activeSubs = new LinkedHashMap<>();
        for (Owned item : records) {
            if (!task.product.equals(item.product)) continue;
            if (item.state == State.INVALID) { failure(task, Code.FAILED); return; }
            if (item.state == State.PURCHASED) {
                if (item.type != ProductType.AUTO_RENEWABLE) { failure(task, Code.FAILED); return; }
                activeSubs.putIfAbsent(item.id, item);
            }
        }
        finish(task, new Result("completed", "", null, null, new ArrayList<>(activeSubs.values()), null, false));
    }

    private void launch(Task task, Code code, List<Product> products, BooleanSupplier ownsAction) {
        if (!ownsAction.getAsBoolean()) {
            failure(task, Code.CANCELLED);
            return;
        }
        if (code != Code.OK) { failure(task, code); return; }
        if (products.size() != 1 || !task.product.equals(products.get(0).id) || products.get(0).type == null) {
            finish(task, status("failed", "This product is unavailable on Google Play."));
            return;
        }
        task.productType = products.get(0).type;
        task.launched = true;
        deadline(task, 600_000);
        Code launched = products.get(0).launch.get();
        if (launched != Code.OK) failure(task, launched);
    }

    private void updated(Task task, Code code, List<Owned> records) {
        if (!task.launched) return;
        if (code != Code.OK) { failure(task, code); return; }
        Owned match = null;
        for (Owned item : records) {
            if (!task.product.equals(item.product)) continue;
            boolean invalidType = (item.type != null && item.type != task.productType)
                    || (task.productType == ProductType.NON_CONSUMABLE && item.autoRenewing);
            if (item.state == State.INVALID || invalidType
                    || (match != null && (match.state != item.state || !match.id.equals(item.id)))) {
                failure(task, Code.FAILED);
                return;
            }
            match = item;
        }
        if (match == null) return;
        task.launched = false;
        if (match.state == State.PENDING) {
            bought(task, match);
            return;
        }
        // Play's listener is app-wide. Confirm the callback in the current
        // ownership query before returning a transaction to Go.
        String expected = match.id;
        deadline(task, 30_000);
        task.client.owned(task.product, once(task, (result, owned) -> {
            if (result != Code.OK) { failure(task, result); return; }
            Owned confirmed = null;
            for (Owned item : owned) {
                if (!task.product.equals(item.product)) continue;
                if (item.state == State.INVALID) { failure(task, Code.FAILED); return; }
                if (item.state == State.PURCHASED && task.productType == item.type && expected.equals(item.id)) {
                    confirmed = item;
                }
            }
            if (confirmed != null) {
                bought(task, confirmed);
                return;
            }
            failure(task, Code.FAILED);
        }));
    }

    private void bought(Task task, Owned item) {
        boolean pending = item.state == State.PENDING;
        finish(task, new Result("completed", "", null, null, null, pending ? null : item, pending));
    }

    private static Result status(String status, String message) {
        return new Result(status, message, null, null, null, null, false);
    }

    private void failure(Task task, Code code) {
        switch (code) {
            case UNAVAILABLE: finish(task, status("unsupported", "Google Play Billing is unavailable.")); break;
            case CANCELLED: finish(task, status("cancelled", "Checkout was cancelled.")); break;
            case ALREADY_OWNED: finish(task, status("failed", "Google Play reports an existing purchase. " + RECOVER)); break;
            default: finish(task, status("failed", "Google Play could not confirm the operation." + recoveryHint(task)));
        }
    }

    private void deadline(Task task, long millis) {
        task.cancelTimeout.run();
        int generation = ++task.deadline;
        task.cancelTimeout = timer.schedule(millis, () -> {
            if (task.deadline == generation) finish(task, status("failed", "Google Play did not respond." + recoveryHint(task)));
        });
    }

    private static String recoveryHint(Task task) {
        return task.operation.equals("purchase") || task.operation.equals("finish") ? " " + RECOVER : "";
    }

    private void safely(Task task, Runnable callback) {
        if (active != task) return;
        try { callback.run(); }
        catch (RuntimeException e) { failure(task, Code.FAILED); }
    }

    private <T> Consumer<T> once(Task task, Consumer<T> callback) {
        boolean[] done = {false};
        return value -> safely(task, () -> {
            if (done[0]) return;
            done[0] = true;
            callback.accept(value);
        });
    }

    private <T,U> BiConsumer<T,U> once(Task task, BiConsumer<T,U> callback) {
        Consumer<Runnable> once = once(task, Runnable::run);
        return (first, second) -> once.accept(() -> callback.accept(first, second));
    }

    private void finish(Task task, Result result) {
        if (retire(task)) task.reply.accept(result);
    }

    private boolean retire(Task task) {
        if (active != task) return false;
        active = null;
        task.cancelTimeout.run();
        if (task.client != null) {
            try { task.client.close(); }
            catch (RuntimeException ignored) { }
        }
        return true;
    }

    void close() {
        closed = true;
        if (active != null) retire(active);
    }

    private static final class Task {
        final String operation, product;
        final Consumer<Result> reply;
        Client client;
        ProductType productType;
        Runnable cancelTimeout = () -> {};
        boolean launched;
        int deadline;
        Task(String operation, String product, Consumer<Result> reply) {
            this.operation=operation; this.product=product; this.reply=reply;
        }
    }
}
