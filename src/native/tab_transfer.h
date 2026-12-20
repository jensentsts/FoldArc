#pragma once
#include <QLocalServer>
#include <QLocalSocket>
#include <QtWidgets>

namespace foldarc {
// Only a single-use, user-local endpoint name travels on the OS drag board.
// Loading can finish after the OS drag loop exits. Retire the source only on ACK.
class TabTransfer final : public QObject {
    QLocalServer server;
    QPointer<QLocalSocket> receiver, incoming;
    QByteArray snapshot;
    QTimer expiry;
    bool delivered = false;
    void deliver() {
        if (!receiver || delivered || snapshot.isEmpty())
            return;
        delivered = true;
        receiver->write(snapshot + '\n');
    }
    void reset() {
        expiry.stop();
        server.close();
        if (receiver)
            receiver->deleteLater();
        receiver = nullptr;
        snapshot.clear();
        ticket.clear();
        delivered = false;
    }

  public:
    static constexpr auto format = "application/x-foldarc-tab-v2";
    QByteArray ticket;
    std::function<void()> committed;
    std::function<void(QString)> restore;
    std::function<void()> failed;
    TabTransfer() {
        expiry.setSingleShot(true);
        connect(&expiry, &QTimer::timeout, this, [this] {
            reset();
            failed();
        });
        server.setSocketOptions(QLocalServer::UserAccessOption);
        connect(&server, &QLocalServer::newConnection, this, [this] {
            receiver = server.nextPendingConnection();
            server.close();
            if (!receiver)
                return;
            connect(receiver, &QLocalSocket::readyRead, this, [this] {
                if (receiver && delivered && receiver->read(1) == "1") {
                    reset();
                    committed();
                }
            });
            deliver();
        });
    }
    bool begin() {
        if (!ticket.isEmpty() || incoming)
            return false;
        ticket = "fa-" + QUuid::createUuid().toString(QUuid::Id128).toLatin1();
        if (!server.listen(QString::fromLatin1(ticket))) {
            reset();
            return false;
        }
        return true;
    }
    void expire() {
        if (!ticket.isEmpty())
            expiry.start(20000);
    }
    void cancel() { reset(); }
    void publish(const QString &wire) {
        if (ticket.isEmpty())
            return;
        if (wire.isEmpty()) {
            reset();
            failed();
            return;
        }
        snapshot = wire.toUtf8();
        deliver();
    }
    void accept(const QByteArray &token) {
        if (incoming || !ticket.isEmpty() ||
            !QRegularExpression("^fa-[a-f0-9]{32}$").match(QString::fromLatin1(token)).hasMatch())
            return;
        auto *client = new QLocalSocket(this);
        incoming = client;
        client->setReadBufferSize(4 * 1024 * 1024);
        connect(client, &QLocalSocket::readyRead, this, [this, client] {
            if (incoming != client || !client->canReadLine())
                return;
            auto line = client->readLine();
            if (!QJsonDocument::fromJson(line).isObject()) {
                finish(false);
                return;
            }
            restore(QString::fromUtf8(line));
        });
        connect(client, &QLocalSocket::errorOccurred, this, [this, client] {
            if (incoming == client)
                finish(false);
        });
        QTimer::singleShot(18000, client, [this, client] {
            if (incoming == client)
                finish(false);
        });
        client->connectToServer(QString::fromLatin1(token));
    }
    void finish(bool ok) {
        auto *client = incoming.data();
        if (!client)
            return;
        incoming = nullptr;
        if (ok) {
            client->write("1");
            client->flush();
        } else
            failed();
        client->disconnectFromServer();
        client->deleteLater();
    }
};
} // namespace foldarc
