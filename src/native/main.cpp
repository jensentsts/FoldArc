// FoldArc desktop. The host owns widgets and the OS event loop. Selection,
// history, search, paging, split groups and archive I/O live in the session.
#include <QtWidgets>
#include <cerrno>
#include <cstdio>
#include <unistd.h>

#include "platform.h"
#include <filesystem>
#include <system_error>

namespace {
constexpr int ActionWidth = 52, ActionHeight = 38;
QIcon actionIcon(const QString &name) {
    auto icon = QIcon::fromTheme(name);
    if (!icon.isNull())
        return icon;
    // Native themes may omit individual commands, notably in offscreen sessions.
    QPixmap pixels(48, 48);
    pixels.fill(Qt::transparent);
    QPainter p(&pixels);
    p.setRenderHint(QPainter::Antialiasing);
    p.scale(2, 2);
    p.setPen(QPen(QApplication::palette().color(QPalette::ButtonText), 1.6, Qt::SolidLine, Qt::RoundCap,
                  Qt::RoundJoin));
    if (name == "edit-copy") {
        p.drawRoundedRect(QRectF(8, 8, 12, 13), 2, 2);
        p.drawLine(4, 15, 4, 4);
        p.drawLine(4, 4, 15, 4);
    } else if (name == "edit-rename") {
        p.drawPolygon(QPolygonF{{4, 20}, {5, 15}, {16, 4}, {20, 8}, {9, 19}});
        p.drawLine(13, 20, 21, 20);
    } else if (name == "document-share") {
        p.drawPolyline(QPolygonF{{11, 5}, {4, 5}, {4, 20}, {19, 20}, {19, 13}});
        p.drawLine(10, 14, 20, 4);
        p.drawPolyline(QPolygonF{{14, 4}, {20, 4}, {20, 10}});
    } else if (name == "edit-cut") {
        p.drawEllipse(QPointF(6, 17), 3, 3);
        p.drawEllipse(QPointF(18, 17), 3, 3);
        p.drawLine(8, 15, 19, 4);
        p.drawLine(16, 15, 5, 4);
    } else {
        p.drawLine(4, 6, 20, 6);
        p.drawLine(10, 3, 14, 3);
        p.drawLine(10, 10, 10, 17);
        p.drawLine(14, 10, 14, 17);
        p.drawPolyline(QPolygonF{{6, 7}, {7, 21}, {17, 21}, {18, 7}});
    }
    p.end();
    return QIcon(pixels);
}
QStringList strings(const QJsonValue &value) {
    QStringList result;
    for (auto item : value.toArray())
        if (item.isString())
            result << item.toString();
    return result;
}
class OutputButton final : public QToolButton {
    QPoint start;

  public:
    QStringList files;
    void mousePressEvent(QMouseEvent *e) override {
        start = e->pos();
        QToolButton::mousePressEvent(e);
    }
    void mouseMoveEvent(QMouseEvent *e) override {
        if (!isDown() || files.isEmpty() ||
            (e->pos() - start).manhattanLength() < QApplication::startDragDistance())
            return QToolButton::mouseMoveEvent(e);
        setDown(false);
        QList<QUrl> urls;
        for (const auto &file : files)
            urls << QUrl::fromLocalFile(file);
        QDrag drag(this);
        auto *mime = new QMimeData;
        mime->setUrls(urls);
        drag.setMimeData(mime);
        drag.setPixmap(icon().pixmap(32, 32));
        drag.exec(Qt::CopyAction);
    }
};
// Copy in a worker. A move never falls back to deleting the original after
// an unsuccessful cross-device rename. Do not follow directory symlinks.
QString transfer(const QStringList &files, const QString &to, bool move) {
    namespace fs = std::filesystem;
    for (const auto &src : files) {
        QFileInfo file(src);
        QDir dir(to);
        const auto dest = dir.filePath(file.fileName());
        if (file.fileName().isEmpty() || !file.exists() || QFileInfo::exists(dest) ||
            QFileInfo(dest).isSymLink())
            return "文件不存在或目标已存在：" + src;
        const auto origin = file.canonicalFilePath();
        const auto folder = dir.canonicalPath();
        if (folder.isEmpty() || origin.isEmpty() ||
            (file.isDir() && (origin == folder || folder.startsWith(origin + "/"))))
            return "目标目录不可用或位于源目录内";
        auto source = fs::path(QFile::encodeName(src).constData());
        auto target = fs::path(QFile::encodeName(dest).constData());
        std::error_code ec;
        if (move) {
            if (!QDir().rename(src, dest))
                return "无法移动：" + src;
        } else {
            fs::copy(source, target, fs::copy_options::recursive | fs::copy_options::copy_symlinks, ec);
            if (ec)
                return src + "\n" + QString::fromStdString(ec.message());
        }
    }
    return {};
}
} // namespace

using Frame = QJsonObject;

static QString droppedFolder(const QMimeData *data) {
    const auto urls = data->urls();
    if (urls.size() != 1 || !urls.first().isLocalFile())
        return {};
    const auto path = urls.first().toLocalFile();
    return QFileInfo(path).isDir() ? path : QString();
}

class FolderTabs final : public QTabBar {
  public:
    std::function<void(QString)> openFolder;
    FolderTabs() {
        setAcceptDrops(true);
        setTabsClosable(true);
        setExpanding(false);
        setElideMode(Qt::ElideMiddle);
        setMovable(true);
        setDocumentMode(true);
        setContextMenuPolicy(Qt::CustomContextMenu);
    }
    void dragEnterEvent(QDragEnterEvent *e) override {
        if (e->mimeData()->urls().size() == 1 && e->mimeData()->urls().first().isLocalFile()) {
            e->setDropAction(Qt::CopyAction);
            e->accept();
        }
    }
    void dropEvent(QDropEvent *e) override {
        const auto folder = droppedFolder(e->mimeData());
        if (!folder.isEmpty()) {
            openFolder(folder);
            e->setDropAction(Qt::CopyAction);
            e->accept();
        }
    }
};

class Listing final : public QTreeWidget {
  public:
    std::function<void(Frame, bool)> pick;
    void mousePressEvent(QMouseEvent *e) override {
        auto *item = itemAt(e->pos());
        if (item && e->button() == Qt::LeftButton) {
            QStyleOptionViewItem option;
            initViewItemOption(&option);
            option.rect = visualItemRect(item);
            option.features |= QStyleOptionViewItem::HasCheckIndicator;
            auto box = style()->subElementRect(QStyle::SE_ItemViewItemCheckIndicator, &option, this);
            if (box.adjusted(-3, -3, 3, 3).contains(e->pos())) {
                pick(row(item), true);
                e->accept();
                return;
            }
        }
        QTreeWidget::mousePressEvent(e);
    }
    void keyPressEvent(QKeyEvent *e) override {
        if (e->key() == Qt::Key_Space && currentItem()) {
            pick(row(currentItem()), true);
            return;
        }
        QTreeWidget::keyPressEvent(e);
    }
    Listing() {
        setRootIsDecorated(false);
        setIconSize(QSize(20, 20));
        setStyleSheet("QTreeView::item { padding: 5px 2px; } QHeaderView::section { padding: 6px; }");
        setUniformRowHeights(true);
        setSelectionMode(ExtendedSelection);
        setHeaderLabels({"名称", "类型", "大小", "修改时间"});
        header()->setSectionResizeMode(0, QHeaderView::Stretch);
        header()->setSectionsClickable(true);
        setColumnWidth(3, 150);
        setDragEnabled(true);
        setContextMenuPolicy(Qt::CustomContextMenu);
    }
    Frame row(QTreeWidgetItem *item) const {
        return item ? item->data(0, Qt::UserRole).toJsonObject() : Frame();
    }
    static int id(Frame r) { return r.value("ID").toInt(r.value("id").toInt()); }
    static QString name(Frame r) { return r.value("name").toString(r.value("Name").toString()); }
    static QString path(Frame r) { return r.value("path").toString(r.value("Path").toString()); }
    static bool folder(Frame r) { return r["Dir"].toBool() || r["icon"] == "folder" || r["icon"] == "drive"; }
    void startDrag(Qt::DropActions) override {
        QList<QUrl> paths;
        for (auto *item : selectedItems()) {
            const auto p = path(row(item));
            if (QDir::isAbsolutePath(p))
                paths.append(QUrl::fromLocalFile(p));
        }
        if (paths.isEmpty())
            return;
        QDrag drag(this);
        auto *data = new QMimeData;
        data->setUrls(paths);
        drag.setMimeData(data);
        if (currentItem())
            drag.setPixmap(currentItem()->icon(0).pixmap(32, 32));
        drag.exec(Qt::CopyAction);
    }
    void populate(QJsonArray rows, QString key) {
        QSignalBlocker guard(this);
        const bool reuse = property("location").toString() == key && topLevelItemCount() == rows.size();
        int offset = verticalScrollBar()->value();
        bool sameWindow = property("location").toString() == key;
        auto focus = row(currentItem());
        setUpdatesEnabled(false);
        if (!reuse)
            clear();
        QTreeWidgetItem *first = nullptr;
        int i = 0;
        for (auto it : rows) {
            auto r = it.toObject();
            auto *line = reuse ? topLevelItem(i) : new QTreeWidgetItem(this);
            ++i;
            const QStringList values{name(r), r["type"].toString(r["Type"].toString()),
                                     r["size"].toString(r["Size"].toString()),
                                     r["date"].toString(r["Date"].toString())};
            for (int col = 0; col < values.size(); ++col)
                line->setText(col, values[col]);
            line->setFlags(line->flags() & ~Qt::ItemIsUserCheckable);
            line->setData(0, Qt::UserRole, r);
            line->setIcon(0, style()->standardIcon(r["icon"] == "drive" ? QStyle::SP_DriveHDIcon
                                                   : folder(r)          ? QStyle::SP_DirIcon
                                                                        : QStyle::SP_FileIcon));
            line->setTextAlignment(2, Qt::AlignRight | Qt::AlignVCenter);
            bool selected = r["selected"].toBool() || r["Selected"].toBool() || r["Picked"].toBool();
            line->setCheckState(0, selected ? Qt::Checked : Qt::Unchecked);
            line->setSelected(selected);
            if (selected && !first)
                first = line;
            if (sameWindow && !focus.isEmpty() && id(focus) == id(r))
                setCurrentItem(line, 0, QItemSelectionModel::NoUpdate);
        }
        setUpdatesEnabled(true);
        setProperty("location", key);
        if (sameWindow)
            verticalScrollBar()->setValue(offset);
        else if (first) {
            setCurrentItem(first, 0, QItemSelectionModel::NoUpdate);
            scrollToItem(first, PositionAtCenter);
        }
    }
};

class Desktop final : public QMainWindow {
    QSocketNotifier input{STDIN_FILENO, QSocketNotifier::Read};
    QByteArray buffer;
    Frame view, panes;
    bool awaiting = false;
    QQueue<Frame> queue;
    FolderTabs *tabs = new FolderTabs;
    Listing *mainList = new Listing, *peer = new Listing;
    QSplitter *split = new QSplitter;
    QLineEdit *path = new QLineEdit, *search = new QLineEdit;
    QStackedWidget *pages = new QStackedWidget;
    QTextBrowser *preview = new QTextBrowser;
    QDockWidget *inspector = new QDockWidget("预览", this);
    QToolBar *commands = addToolBar("操作"), *navigation = addToolBar("位置");
    QTimer poll, resizeDelay;
    QLabel *page = new QLabel;
    QProgressBar *progress = new QProgressBar;
    QAction *save, *test, *extract, *compress, *add, *newTab, *divide, *previous, *next;
    int active = 0;
    void pump() {
        if (awaiting || queue.isEmpty())
            return;
        auto line = QJsonDocument(queue.dequeue()).toJson(QJsonDocument::Compact) + '\n';
        awaiting = true;
        if (fwrite(line.constData(), 1, line.size(), stdout) != size_t(line.size()) || fflush(stdout) != 0)
            qApp->exit(1);
    }
    void send(QString op, int id = 0, QString value = {}, QString password = {}, bool toggle = false) {
        auto keys = QApplication::keyboardModifiers();
        Frame data{{"op", op},
                   {"id", id},
                   {"value", value},
                   {"password", password},
                   {"multi", toggle || keys.testFlag(Qt::ControlModifier)},
                   {"range", !toggle && keys.testFlag(Qt::ShiftModifier)}};
        if (!queue.isEmpty() && queue.back()["op"] == op && (op == "paneResize" || op == "search"))
            queue.back() = data;
        else
            queue.enqueue(data);
        pump();
    }
    void sendPaths(QString op, const QStringList &paths) {
        queue.enqueue(Frame{{"op", op}, {"paths", QJsonArray::fromStringList(paths)}});
        pump();
    }
    void receive() {
        char bytes[32768];
        auto n = ::read(STDIN_FILENO, bytes, sizeof(bytes));
        if (n < 0 && errno == EINTR)
            return;
        if (n <= 0) {
            qApp->exit(1);
            return;
        }
        buffer.append(bytes, int(n));
        if (!buffer.endsWith('\n'))
            return;
        auto doc = QJsonDocument::fromJson(buffer);
        buffer.clear();
        if (!doc.isObject()) {
            qApp->exit(1);
            return;
        }
        view = doc.object();
        apply();
        awaiting = false;
        pump();
        finishMenu();
    }
    void open() {
        auto file = QFileDialog::getOpenFileName(this, "打开压缩包");
        if (!file.isEmpty())
            send("open", 0, file);
    }
    void settings() {
        QDialog dialog(this);
        dialog.setWindowTitle("设置");
        QVBoxLayout layout(&dialog);
        QGroupBox group("压缩与解压 · 完成后的操作");
        QVBoxLayout options(&group);
        for (auto pair :
             {qMakePair("revealPack", "压缩后打开压缩包所在目录"), qMakePair("reveal", "解压后打开输出目录"),
              qMakePair("revealInApp", "使用叠卷查看上述目录")}) {
            auto *box = new QCheckBox(pair.second);
            box->setChecked(view["prefs"].toObject()[pair.first].toBool());
            options.addWidget(box);
            connect(box, &QCheckBox::toggled, this, [this, pair] { send("pref", 0, pair.first); });
        }
        layout.addWidget(&group);
        dialog.exec();
    }
    void createActions() {
        auto action = [this](QToolBar *bar, QString name, auto callback, QKeySequence key = {}) {
            auto *a = bar->addAction(name);
            connect(a, &QAction::triggered, this, callback);
            if (!key.isEmpty())
                a->setShortcut(key);
            return a;
        };
        action(commands, "首页", [this] { send("home"); });
        action(commands, "文件管理器", [this] { send("manager"); });
        action(commands, "打开", [this] { open(); }, QKeySequence::Open);
        action(commands, "新建压缩包", [this] { send("new"); }, QKeySequence::New);
        add = action(commands, "添加", [this] {
            auto files = QFileDialog::getOpenFileNames(this, "添加文件");
            if (!files.isEmpty())
                sendPaths("add", files);
        });
        compress = action(commands, "压缩所选", [this] { send("compress"); });
        save = action(
            commands, "保存",
            [this] {
                auto p = QFileDialog::getSaveFileName(this, "保存压缩包", "Archive.zip");
                if (!p.isEmpty())
                    send("save", 0, p);
            },
            QKeySequence::Save);
        test = action(commands, "测试", [this] { send("test"); });
        extract = action(commands, "解压到", [this] {
            auto p = QFileDialog::getExistingDirectory(this, "解压到");
            if (!p.isEmpty())
                send("extract", 0, p);
        });
        action(commands, "设置", [this] { settings(); }, QKeySequence::Preferences);
        action(navigation, "←", [this] { send("back"); }, QKeySequence::Back);
        action(navigation, "→", [this] { send("forward"); }, QKeySequence::Forward);
        action(navigation, "↑", [this] { send("up"); }, QKeySequence("Alt+Up"));
        action(navigation, "刷新", [this] { send("refresh"); }, QKeySequence::Refresh);
        navigation->addWidget(path);
        path->setMinimumWidth(180);
        path->addAction(style()->standardIcon(QStyle::SP_ArrowForward), QLineEdit::TrailingPosition);
        connect(path->actions().last(), &QAction::triggered, this,
                [this] { send("address", 0, path->text()); });
        connect(path, &QLineEdit::returnPressed, this, [this] { send("address", 0, path->text()); });
        divide = action(navigation, "分栏", [this] { send("paneSplit"); });
        search->setPlaceholderText("搜索");
        search->setClearButtonEnabled(true);
        search->setMaximumWidth(300);
        navigation->addWidget(search);
        connect(search, &QLineEdit::textEdited, this, [this](const QString &s) { send("search", 0, s); });
        connect(search, &QLineEdit::returnPressed, this, [this] { send("search", 0, search->text()); });
        auto key = [this](QKeySequence seq, auto callback) {
            auto *shortcut = new QShortcut(seq, mainList);
            shortcut->setContext(Qt::WidgetWithChildrenShortcut);
            connect(shortcut, &QShortcut::activated, this, callback);
        };
        key(QKeySequence::SelectAll, [this] { send("all"); });
        key(QKeySequence::Copy, [this] {
            auto files = strings(view["paths"]);
            if (!files.isEmpty())
                platform::putFiles(files, false);
        });
        key(QKeySequence::Cut, [this] {
            auto files = strings(view["paths"]);
            if (!files.isEmpty())
                platform::putFiles(files, true);
        });
        key(QKeySequence::Paste, [this] { paste(view["folderPath"].toString()); });
        key(QKeySequence::Delete, [this] {
            auto files = strings(view["paths"]);
            if (!files.isEmpty())
                trash(files);
        });
        key(QKeySequence(Qt::Key_F2), [this] {
            auto files = strings(view["paths"]);
            if (files.size() == 1)
                rename(files.first());
        });
        auto *find = new QShortcut(QKeySequence::Find, this);
        connect(find, &QShortcut::activated, this, [this] {
            search->setFocus();
            search->selectAll();
        });
        newTab = action(navigation, "＋", [this] { send("paneNew"); }, QKeySequence::AddTab);
        previous = action(navigation, "‹", [this] { send("page", view["page"].toInt() - 1); });
        navigation->addWidget(page);
        next = action(navigation, "›", [this] { send("page", view["page"].toInt() + 1); });
    }
    QDockWidget *folders = new QDockWidget("目录", this);
    QTreeView *tree = new QTreeView;
    QFileSystemModel *directories = new QFileSystemModel(this);
    QToolBar *outputs = new QToolBar(this);
    OutputButton *published = new OutputButton;
    bool pendingMenu = false;
    int menuTab = 0;
    QString menuName;
    QPoint menuPos;
    QPointer<QThread> transferJob;
    bool browsing = false;
    void createPanels() {
        folders->setWidget(tree);
        folders->setMinimumWidth(150);
        addDockWidget(Qt::LeftDockWidgetArea, folders);
        directories->setFilter(QDir::AllDirs | QDir::NoDotAndDotDot | QDir::Drives);
        directories->setOption(QFileSystemModel::DontUseCustomDirectoryIcons, true);
        tree->setModel(directories);
        for (int i = 1; i < directories->columnCount(); ++i)
            tree->hideColumn(i);
        tree->setHeaderHidden(true);
        tree->setUniformRowHeights(true);
        tree->setStyleSheet("QTreeView::item { padding: 5px 0; }");
        tree->setDragEnabled(true);
        tree->setContextMenuPolicy(Qt::CustomContextMenu);
        connect(tree, &QTreeView::clicked, this,
                [this](const QModelIndex &i) { send("address", 0, directories->filePath(i)); });
        connect(tree, &QWidget::customContextMenuRequested, this, [this](QPoint p) {
            auto i = tree->indexAt(p);
            if (!i.isValid())
                return;
            auto dir = directories->filePath(i);
            QMenu menu;
            menu.addAction("打开", this, [this, dir] { send("address", 0, dir); });
            menu.addAction("在新标签页中打开", this, [this, dir] { send("paneFolder", 0, dir); })
                ->setEnabled(newTab->isEnabled());
            menu.addAction("在新窗口中打开", this, [this, dir] { send("window", 0, dir); });
            copyText(menu, "复制路径", dir);
            pasteAction(menu, dir, "粘贴到此文件夹");
            menu.exec(tree->viewport()->mapToGlobal(p));
        });
        commands->addAction(folders->toggleViewAction());
        commands->addAction(inspector->toggleViewAction());
        published->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
        published->setIcon(style()->standardIcon(QStyle::SP_FileIcon));
        published->setAutoRaise(true);
        published->setMaximumWidth(205);
        connect(published, &QToolButton::clicked, this, [this] { send("revealPacked"); });
        outputs->addWidget(published);
        outputs->addAction("定位", this, [this] { send("revealPacked"); });
        outputs->addAction("复制文件", this, [this] { platform::putFiles(published->files, false); });
        outputs->addAction("复制路径", this,
                           [this] { QApplication::clipboard()->setText(published->files.join("\n")); });
        outputs->addAction("更多", this, [this] {
            QMenu menu;
            menu.addAction("在新窗口中打开", this,
                           [this, p = published->files.first()] { send("window", 0, p); });
            if (view["archive"].toBool())
                menu.addAction(test);
            const auto label = platform::shareLabel(published->files);
            if (!label.isEmpty())
                menu.addAction(label, this,
                               [this, files = published->files] { platform::share(files, this); });
            platform::addFileActions(menu, published->files, this);
            menu.exec(QCursor::pos());
        });
        outputs->hide();
        statusBar()->addPermanentWidget(outputs);
    }
    void syncPanels(bool home, bool busy) {
        if (browsing == home) {
            browsing = !home;
            inspector->setVisible(!home && !inspector->property("hiddenByUser").toBool());
            folders->setVisible(!home && !folders->property("hiddenByUser").toBool());
        }
        if (!home && folders->isVisible() && view["localFolder"].toBool()) {
            const auto dir = view["folderPath"].toString();
            if (!dir.isEmpty() && tree->property("path").toString() != dir) {
                tree->setProperty("path", dir);
                if (directories->rootPath().isEmpty())
                    directories->setRootPath(QDir::rootPath());
                auto index = directories->index(dir);
                tree->setCurrentIndex(index);
                tree->scrollTo(index, QAbstractItemView::EnsureVisible);
            }
        }
        published->files = strings(view["packedFiles"]);
        outputs->setVisible(!busy && !published->files.isEmpty());
        if (!published->files.isEmpty()) {
            auto label = published->files.size() == 1 ? QFileInfo(published->files.first()).fileName()
                                                      : QString("%1 个文件").arg(published->files.size());
            published->setText(published->fontMetrics().elidedText(label, Qt::ElideMiddle, 161));
            published->setToolTip(published->files.join("\n"));
        }
    }
    void fillTabs(QMenu &menu, Frame tab) {
        const auto dir = tab["Path"].toString();
        const int id = tab["ID"].toInt();
        const bool paired = tab["Part"].toInt() != 0;
        menu.addAction("新建标签页", this, [this] { send("paneNew"); })->setEnabled(newTab->isEnabled());
        menu.addAction("复制标签页", this,
                       [this, dir] { send(dir.isEmpty() ? "paneRoot" : "paneFolder", 0, dir); })
            ->setEnabled(newTab->isEnabled());
        if (!dir.isEmpty()) {
            menu.addAction("在新窗口中打开", this, [this, dir] { send("window", 0, dir); });
            copyText(menu, "复制路径", dir);
        }
        menu.addSeparator();
        for (auto item : {qMakePair("左右分栏", "right"), qMakePair("上下分栏", "bottom")})
            menu.addAction(item.first, this, [this, id, item] { send("paneDock", id, item.second); })
                ->setEnabled(paired || id != active || newTab->isEnabled());
        menu.addAction("解除分栏", this, [this, id] { send("paneDetach", id); })->setEnabled(paired);
        menu.addSeparator();
        for (auto item : {qMakePair("关闭标签页", "paneClose"), qMakePair("关闭其他标签页", "paneKeep")})
            menu.addAction(item.first, this, [this, id, item] { send(item.second, id); })
                ->setEnabled(tabs->count() > 1);
    }
    void tabMenu(QPoint point) {
        QMenu menu;
        int i = tabs->tabAt(point);
        if (i >= 0)
            fillTabs(menu, tabs->tabData(i).toJsonObject());
        else
            menu.addAction(newTab);
        menu.exec(tabs->mapToGlobal(point));
    }
    void copyText(QMenu &menu, QString label, QString text) {
        menu.addAction(label, this, [text] { QApplication::clipboard()->setText(text); });
    }
    void rename(const QString &path) {
        const QFileInfo info(path);
        bool ok = false;
        const auto name =
            QInputDialog::getText(this, "重命名", "名称", QLineEdit::Normal, info.fileName(), &ok);
        if (!ok || name == info.fileName())
            return;
        if (name.isEmpty() || name == "." || name == ".." || name.contains('/') ||
            !info.dir().rename(info.fileName(), name)) {
            QMessageBox::warning(this, "重命名", "名称无效、目标已存在或无法修改");
            return;
        }
        send("refresh");
    }
    void trash(const QStringList &files) {
        if (QMessageBox::question(this, "移入回收站", QString("将 %1 项移入回收站？").arg(files.size()),
                                  QMessageBox::Yes | QMessageBox::Cancel,
                                  QMessageBox::Cancel) != QMessageBox::Yes)
            return;
        for (const auto &path : files) {
            QFile file(path);
            if (!file.moveToTrash()) {
                QMessageBox::warning(this, "移入回收站", file.errorString());
                break;
            }
        }
        send("refresh");
    }
    void fileActions(QMenu &menu, const QStringList &files) {
        auto *actions = new QWidgetAction(&menu);
        auto *bar = new QWidget;
        auto *layout = new QHBoxLayout(bar);
        layout->setContentsMargins(4, 2, 4, 2);
        layout->setSpacing(0);
        layout->addStretch();
        auto addAction = [&](QString icon, QString label, auto fn) {
            auto *button = new QToolButton(bar);
            button->setAutoRaise(true);
            button->setFixedSize(ActionWidth, ActionHeight);
            button->setAccessibleName(label);
            button->setToolTip(label);
            button->setIcon(actionIcon(icon));
            button->setIconSize(QSize(18, 18));
            connect(button, &QToolButton::clicked, this, [&menu, fn] {
                menu.close();
                fn();
            });
            layout->addWidget(button);
            return button;
        };
        addAction("edit-cut", "剪切", [files] { platform::putFiles(files, true); });
        addAction("edit-copy", "复制", [files] { platform::putFiles(files, false); });
        addAction("edit-rename", "重命名", [this, files] {
            rename(files.first());
        })->setEnabled(files.size() == 1);
        const auto label = platform::shareLabel(files);
        addAction("document-share", label.isEmpty() ? "共享" : label, [this, files] {
            platform::share(files, this);
        })->setEnabled(!label.isEmpty());
        addAction("user-trash", "移入回收站", [this, files] { trash(files); });
        layout->addStretch();
        actions->setDefaultWidget(bar);
        menu.addAction(actions);
        menu.addSeparator();
    }
    void paste(const QString &folder) {
        const auto *clip = QApplication::clipboard()->mimeData();
        if (!clip || folder.isEmpty() || transferJob)
            return;
        QStringList files;
        for (const auto &url : clip->urls())
            if (url.isLocalFile())
                files << url.toLocalFile();
        if (files.isEmpty())
            return;
        bool move = platform::clipboardCut();
        if (move && QMessageBox::question(
                        this, "移动", QString("将 %1 项移动到 %2？").arg(files.size()).arg(folder),
                        QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel) != QMessageBox::Yes)
            return;
        statusBar()->showMessage(move ? "正在移动…" : "正在复制…");
        auto *worker = QThread::create([this, files, folder, move] {
            auto error = transfer(files, folder, move);
            QMetaObject::invokeMethod(
                this,
                [this, error] {
                    if (!error.isEmpty())
                        QMessageBox::warning(this, "文件操作", error);
                    send("refresh");
                },
                Qt::QueuedConnection);
        });
        transferJob = worker;
        connect(worker, &QThread::finished, worker, &QObject::deleteLater);
        worker->start(QThread::LowPriority);
    }
    void pasteAction(QMenu &menu, const QString &dir, QString caption) {
        auto *clip = QApplication::clipboard()->mimeData();
        menu.addAction(caption, this, [this, dir] { paste(dir); })
            ->setEnabled(!transferJob && clip && clip->hasUrls());
    }
    void fillBackground(QMenu &menu) {
        if (view["localFolder"].toBool()) {
            auto folder = view["folderPath"].toString();
            menu.addAction("新建文件夹…", this, [this, folder] {
                const auto name = QInputDialog::getText(this, "新建文件夹", "名称");
                if (name.isEmpty())
                    return;
                if (name == "." || name == ".." || name.contains('/') || !QDir(folder).mkdir(name)) {
                    QMessageBox::warning(this, "新建文件夹", "名称无效、目标已存在或无法创建");
                    return;
                }
                send("refresh");
            });
            pasteAction(menu, folder, "粘贴");
            copyText(menu, "复制当前路径", folder);
            menu.addAction("刷新", this, [this] { send("refresh"); });
            menu.addSeparator();
        }
        if (view["archive"].toBool() || view["draft"].toBool()) {
            menu.addAction(add);
            menu.addAction(save);
            if (!view["draft"].toBool()) {
                menu.addAction(extract);
                menu.addAction(test);
            }
            menu.addSeparator();
        }
        auto *sort = menu.addMenu("排序");
        for (auto by : {qMakePair("名称", "name"), qMakePair("类型", "type"), qMakePair("大小", "size"),
                        qMakePair("修改时间", "modified")})
            sort->addAction(by.first, this, [this, by] { send("sort", 0, by.second); });
        for (auto op : {qMakePair("全选", "all"), qMakePair("反选", "invert"), qMakePair("取消选择", "none")})
            menu.addAction(op.first, this, [this, op] { send(op.second); });
        menu.addSeparator();
        menu.addAction(folders->toggleViewAction());
        menu.addAction(inspector->toggleViewAction());
    }
    void fillMenu(QMenu &menu, Frame row) {
        if (row.isEmpty()) {
            fillBackground(menu);
            return;
        }
        auto p = Listing::path(row);
        bool local = view["localFolder"].toBool() && QDir::isAbsolutePath(p);
        auto files = local ? strings(view["paths"]) : QStringList{};
        if (local && !files.contains(p))
            files = {p};
        bool single = local ? files.size() == 1 : view["selected"].toInt() <= 1;
        if (local)
            fileActions(menu, files);
        if (single)
            menu.addAction("打开", this, [this, row] { enter(row); });
        if (single && Listing::folder(row) && QDir::isAbsolutePath(p)) {
            menu.addAction("在新标签页中打开", this, [this, p] { send("paneFolder", 0, p); })
                ->setEnabled(newTab->isEnabled());
            menu.addAction("在新窗口中打开", this, [this, p] { send("window", 0, p); });
            if (local)
                pasteAction(menu, p, "粘贴到此文件夹");
        }
        if (local) {
            if (single && row["archive"].toBool()) {
                for (auto op :
                     {qMakePair("智能解压", "archiveSmart"), qMakePair("解压到同名文件夹", "archiveExtract"),
                      qMakePair("校验压缩包", "archiveTest")})
                    menu.addAction(op.first, this, [this, op] { send(op.second); });
            }
            auto *pack = menu.addMenu("压缩");
            pack->addAction(compress);
            pack->addAction("快速压缩为 ZIP", this, [this] { send("packNow"); });
            pack->addAction("快速压缩为 7Z", this, [this] { send("packSeven"); });
            if (!single)
                pack->addAction("分别压缩为 ZIP", this, [this] { send("packEach"); });
            if (single)
                menu.addAction(view["revealLabel"].toString("在文件管理器中显示"), this,
                               [this, row, p] { send("revealItems", Listing::id(row), p); });
            platform::addFileActions(menu, files, this);
        } else if (view["archive"].toBool() && !view["draft"].toBool()) {
            menu.addAction(extract);
            menu.addAction("智能解压", this, [this] { send("smart"); });
            menu.addAction(test);
        }
        menu.addSeparator();
        QStringList names;
        for (const auto &file : files)
            names << QFileInfo(file).fileName();
        if (names.isEmpty()) {
            for (const auto &v : view["rows"].toArray())
                if (v.toObject()["selected"].toBool())
                    names << Listing::name(v.toObject());
            if (names.isEmpty())
                names << Listing::name(row);
        }
        copyText(menu, "复制文件名", names.join("\n"));
        if (local || !p.isEmpty())
            copyText(menu, "复制路径", local ? files.join("\n") : p);
        menu.addAction("属性", this, [this, row, files] {
            QMessageBox info(this);
            info.setWindowTitle("属性");
            info.setTextFormat(Qt::PlainText);
            info.setText(files.size() > 1 ? QString("已选择 %1 项").arg(files.size()) : Listing::name(row));
            info.setInformativeText(files.size() > 1
                                        ? files.join("\n")
                                        : QStringList{Listing::path(row), row["type"].toString(),
                                                      row["size"].toString(), row["date"].toString()}
                                              .join("\n")
                                              .trimmed());
            info.exec();
        });
    }
    void listMenu(Listing *source, QPoint point) {
        auto row = source->row(source->itemAt(point));
        auto pos = source->viewport()->mapToGlobal(point);
        if (source == peer || (!row.isEmpty() && !row["selected"].toBool())) {
            pendingMenu = true;
            menuPos = pos;
            menuTab = source == peer ? panes["PeerID"].toInt() : active;
            menuName = Listing::name(row);
            if (source == peer && (row.isEmpty() || row["Selected"].toBool() || row["selected"].toBool()))
                send("paneActivate");
            else
                source->pick(row, false);
            return;
        }
        popupMenu(row, pos);
    }
    void popupMenu(Frame row, QPoint pos) {
        QMenu menu;
        fillMenu(menu, row);
        menu.exec(pos);
    }
    void finishMenu() {
        if (!pendingMenu || awaiting || !queue.isEmpty() || view["busy"].toBool())
            return;
        pendingMenu = false;
        if (active != menuTab || !view["error"].toString().isEmpty())
            return;
        if (menuName.isEmpty()) {
            popupMenu({}, menuPos);
            return;
        }
        for (auto v : view["rows"].toArray()) {
            auto row = v.toObject();
            if (Listing::name(row) == menuName && row["selected"].toBool()) {
                popupMenu(row, menuPos);
                return;
            }
        }
    }
    void enter(Frame row) {
        if (view["locationGrid"].toBool())
            send("address", 0, Listing::path(row));
        else
            send("enter", Listing::id(row));
    }
    void populateTabs() {
        QSignalBlocker guard(tabs);
        auto items = panes["Items"].toArray();
        while (tabs->count() > items.size())
            tabs->removeTab(tabs->count() - 1);
        for (int i = 0; i < items.size(); ++i) {
            auto t = items.at(i).toObject();
            if (i >= tabs->count())
                tabs->addTab("");
            tabs->setTabText(i, t["Title"].toString());
            tabs->setTabIcon(i, style()->standardIcon(t["Path"].toString().isEmpty() ? QStyle::SP_ComputerIcon
                                                                                     : QStyle::SP_DirIcon));
            tabs->setTabData(i, t);
            tabs->setTabToolTip(i, t["Path"].toString());
            if (t["Active"].toBool()) {
                tabs->setCurrentIndex(i);
                active = t["ID"].toInt();
            }
        }
        bool visible = panes["Open"].toBool();
        tabs->setVisible(visible);
        divide->setVisible(visible);
        newTab->setVisible(visible);
        newTab->setEnabled(items.size() < 8);
        divide->setToolTip(panes["Split"].toBool() ? "解除分栏" : "分栏");
        divide->setChecked(panes["Split"].toBool());
    }
    void apply() {
        panes = view["panes"].toObject();
        populateTabs();
        bool home = view["home"].toBool(), busy = view["busy"].toBool(), dual = panes["Split"].toBool();
        pages->setCurrentIndex(home ? 0 : 1);
        setWindowTitle(view["title"].toString() + "  ·  FoldArc");
        statusBar()->setVisible(!home);
        navigation->setVisible(!home);
        syncPanels(home, busy);
        statusBar()->showMessage(view["summary"].toString() + "   " + view["status"].toString());
        progress->setVisible(busy);
        if (!search->hasFocus())
            search->setText(view["query"].toString());
        if (!path->hasFocus())
            path->setText(view["address"].toString());
        auto number = view["page"].toInt(), count = qMax(1, view["pages"].toInt());
        previous->setVisible(count > 1);
        previous->setEnabled(number > 0);
        next->setVisible(count > 1);
        next->setEnabled(number + 1 < count);
        page->setVisible(count > 1);
        page->setText(QString("%1 / %2").arg(number + 1).arg(count));
        QString key = QString::number(active) + "|" + view["address"].toString() + "|" +
                      QString::number(number) + "|" + view["query"].toString();
        mainList->populate(view["rows"].toArray(), key);
        peer->setVisible(dual);
        if (dual) {
            split->setOrientation(panes["Stacked"].toBool() ? Qt::Vertical : Qt::Horizontal);
            int index = panes["PeerLeft"].toBool() ? 0 : 1;
            if (split->indexOf(peer) != index)
                split->insertWidget(index, peer);
            peer->populate(panes["PeerRows"].toArray(), panes["PeerTitle"].toString());
            int ratio = panes["Ratio"].toInt(500);
            if (!resizeDelay.isActive())
                split->setSizes({ratio, 1000 - ratio});
        }
        auto archive = view["archive"].toBool(), draft = view["draft"].toBool();
        save->setEnabled(archive || draft);
        add->setEnabled(draft || (archive && !view["locked"].toBool(true)));
        extract->setEnabled(archive && !draft);
        test->setEnabled(archive && !draft);
        compress->setEnabled((view["localFolder"].toBool() && view["selected"].toInt() > 0) ||
                             (dual && (panes["PeerView"].toObject()["selected"].toInt() > 0 ||
                                       panes["PeerView"].toObject()["Selected"].toInt() > 0)));
        QString text = view["previewTitle"].toString() + "\n" + view["previewInfo"].toString() + "\n\n" +
                       view["text"].toString();
        preview->setPlainText(text.trimmed());
        auto bytes = QByteArray::fromBase64(view["image"].toString().toLatin1());
        if (!bytes.isEmpty()) {
            QImage img = QImage::fromData(bytes);
            if (!img.isNull())
                preview->textCursor().insertImage(img.scaled(qMax(96, preview->width() - 28), 700,
                                                             Qt::KeepAspectRatio, Qt::SmoothTransformation));
        }
        if (busy)
            poll.start(70);
        else if (view["dialog"].isObject()) {
            auto d = view["dialog"].toObject();
            QString title = d["Title"].toString(),
                    detail = d["Detail"].toString() + "\n" + d["Note"].toString();
            if (d["Input"].toBool() || d["Secret"].toBool()) {
                bool ok;
                QString result = QInputDialog::getText(
                    this, title, detail, d["Secret"].toBool() ? QLineEdit::Password : QLineEdit::Normal,
                    d["Name"].toString(), &ok);
                send("answer", ok ? 1 : 0, result);
            } else {
                QMessageBox box(QMessageBox::Question, title, detail, QMessageBox::Cancel, this);
                QList<QAbstractButton *> answers;
                for (auto key : {"Primary", "Secondary", "Other"}) {
                    auto label = d[key].toString();
                    answers.append(label.isEmpty() ? nullptr : box.addButton(label, QMessageBox::ActionRole));
                }
                box.exec();
                send("answer", box.clickedButton() ? answers.indexOf(box.clickedButton()) + 1 : 0);
            }
        } else if (!view["error"].toString().isEmpty()) {
            statusBar()->showMessage(view["error"].toString());
            if (home)
                QMessageBox::warning(this, "FoldArc", view["error"].toString());
        }
    }
    void closeEvent(QCloseEvent *e) override {
        if (view["busy"].toBool() || awaiting || transferJob) {
            e->ignore();
            return;
        }
        if (view["hasDirty"].toBool() && QMessageBox::question(this, "FoldArc", "放弃未保存的修改？",
                                                               QMessageBox::Yes | QMessageBox::Cancel,
                                                               QMessageBox::Cancel) != QMessageBox::Yes)
            e->ignore();
    }
    void dragEnterEvent(QDragEnterEvent *e) override {
        if (e->mimeData()->hasUrls()) {
            e->setDropAction(Qt::CopyAction);
            e->accept();
        }
    }
    void dropEvent(QDropEvent *e) override {
        auto urls = e->mimeData()->urls();
        QStringList files;
        for (const auto &url : urls)
            if (url.isLocalFile())
                files << url.toLocalFile();
        if (files.isEmpty())
            return;
        if (add->isEnabled())
            sendPaths("add", files);
        else if (files.size() == 1)
            send("open", 0, files.first());
        else
            sendPaths("new", files);
        e->setDropAction(Qt::CopyAction);
        e->accept();
    }

  public:
#ifdef FOLDARC_UI_TEST
    int verify() {
        auto settled = [this] {
            QElapsedTimer limit;
            limit.start();
            do {
                QCoreApplication::processEvents(QEventLoop::AllEvents, 50);
                if (!awaiting && queue.isEmpty() && !view["busy"].toBool() && !view.isEmpty()) {
                    if (!view["error"].toString().isEmpty())
                        qWarning() << view["error"].toString();
                    return view["error"].toString().isEmpty();
                }
                QThread::msleep(10);
            } while (limit.elapsed() < 4500);
            qWarning() << "timeout" << view["status"] << view["busy"];
            return false;
        };
        if (!settled() || !mainList->isVisible() || !mainList->topLevelItemCount())
            return 3;
        auto files = mainList->findItems("example.txt", Qt::MatchExactly);
        if (files.size() != 1)
            return 4;
        auto toggle = [&] {
            mainList->setCurrentItem(files.first());
            QKeyEvent key(QEvent::KeyPress, Qt::Key_Space, Qt::NoModifier);
            QApplication::sendEvent(mainList, &key);
            return settled();
        };
        if (!toggle() || files.first()->checkState(0) != Qt::Checked)
            return 5;
        if (!grab().save("desktop.png"))
            return 6;
        auto menuCheck = [this](bool single) {
            QMenu menu;
            auto row = mainList->row(mainList->currentItem());
            fillMenu(menu, row);
            menu.ensurePolished();
            menu.resize(menu.sizeHint());
            auto buttons = menu.findChildren<QToolButton *>();
            if (buttons.size() != 5)
                return false;
            for (int i = 0; i < buttons.size(); ++i) {
                auto *b = buttons[i];
                if (b->size() != QSize(ActionWidth, ActionHeight) || b->icon().isNull() ||
                    (i != 3 && b->isEnabled() != (single || i != 2)))
                    return false;
            }
            return menu.grab().save(single ? "menu.png" : "multi-menu.png");
        };
        if (!menuCheck(true))
            return 7;
        if (!toggle() || files.first()->checkState(0) != Qt::Unchecked)
            return 8;
        send("all");
        if (!settled() || view["selected"].toInt() < 2 || !menuCheck(false))
            return 9;
        send("none");
        if (!settled())
            return 10;
        send("paneSplit");
        if (!settled() || !peer->isVisible() || tabs->count() != 2)
            return 11;
        auto id = panes["PeerID"].toInt();
        send("paneDock", id, "top");
        if (!settled() || split->orientation() != Qt::Vertical)
            return 12;
        grab().save("split.png");
        send("paneKeep", id);
        if (!settled() || tabs->count() != 1 || active != id || peer->isVisible())
            return 13;
        auto sample = mainList->findItems("example.txt", Qt::MatchExactly);
        if (sample.size() != 1)
            return 14;
        mainList->pick(mainList->row(sample.first()), false);
        if (!settled() || view["selected"].toInt() != 1)
            return 15;
        send("packNow");
        if (!settled() || !outputs->isVisible() || view["selected"].toInt() != 1 ||
            !QFile::exists("sample/example.zip"))
            return 16;
        auto result = strings(view["paths"]);
        if (result.size() != 1 || !result.first().endsWith("/example.zip"))
            return 17;
        grab().save("packed.png");
        send("open", 0, result.first());
        if (!settled() || !view["archive"].toBool())
            return 18;
        send("test");
        if (!settled())
            return 19;
        return 0;
    }
#endif
    Desktop() {
        setAcceptDrops(true);
        commands->setStyleSheet("QToolButton { padding: 7px 9px; }");
        navigation->setStyleSheet(
            "QLineEdit { min-height: 30px; padding: 0 6px; } QToolButton { padding: 5px; }");
        tabs->setStyleSheet("QTabBar::tab { min-height: 29px; padding: 2px 10px; }");
        commands->setMovable(false);
        navigation->setMovable(false);
        insertToolBarBreak(navigation);
        createActions();
        divide->setCheckable(true);
        createPanels();
        for (auto *panel : {folders, inspector}) {
            panel->hide();
            connect(panel->toggleViewAction(), &QAction::triggered, this,
                    [panel](bool shown) { panel->setProperty("hiddenByUser", !shown); });
        }
        auto *body = new QWidget;
        auto *layout = new QVBoxLayout(body);
        layout->setContentsMargins(0, 0, 0, 0);
        layout->setSpacing(0);
        setCentralWidget(body);
        layout->addWidget(tabs);
        layout->addWidget(pages);
        auto *home = new QWidget;
        auto *grid = new QGridLayout(home);
        grid->setContentsMargins(36, 36, 36, 36);
        grid->setSpacing(16);
        auto card = [this, grid](QString text, QStyle::StandardPixmap icon, int row, int column, int span,
                                 auto fn) {
            auto *button = new QPushButton(style()->standardIcon(icon), text);
            button->setIconSize(QSize(36, 36));
            button->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Expanding);
            grid->addWidget(button, row, column, 1, span);
            connect(button, &QPushButton::clicked, this, fn);
        };
        card("打开文件或拖放到这里", QStyle::SP_DialogOpenButton, 0, 0, 2, [this] { open(); });
        card("新建压缩包", QStyle::SP_FileDialogNewFolder, 1, 0, 1, [this] { send("new"); });
        card("文件管理器", QStyle::SP_ComputerIcon, 1, 1, 1, [this] { send("manager"); });
        pages->addWidget(home);
        pages->addWidget(split);
        split->addWidget(mainList);
        split->addWidget(peer);
        split->setChildrenCollapsible(false);
        inspector->setWidget(preview);
        inspector->setFeatures(QDockWidget::DockWidgetClosable);
        addDockWidget(Qt::RightDockWidgetArea, inspector);
        progress->setRange(0, 0);
        progress->setMaximumHeight(5);
        progress->hide();
        statusBar()->addPermanentWidget(progress);
        poll.setSingleShot(true);
        resizeDelay.setSingleShot(true);
        connect(&poll, &QTimer::timeout, this, [this] { send("state"); });
        connect(split, &QSplitter::splitterMoved, this, [this] { resizeDelay.start(120); });
        connect(&resizeDelay, &QTimer::timeout, this, [this] {
            auto sizes = split->sizes();
            if (sizes.size() == 2 && panes["Split"].toBool())
                send("paneResize", panes["PeerID"].toInt(),
                     QString::number(1000 * sizes[0] / qMax(1, sizes[0] + sizes[1])));
        });
        tabs->openFolder = [this](QString folder) { send("paneFolder", 0, folder); };
        connect(tabs, &QTabBar::customContextMenuRequested, this, &Desktop::tabMenu);
        connect(tabs, &QTabBar::currentChanged, this, [this](int i) {
            if (i >= 0)
                send("paneSelect", tabs->tabData(i).toJsonObject()["ID"].toInt());
        });
        connect(tabs, &QTabBar::tabCloseRequested, this,
                [this](int i) { send("paneClose", tabs->tabData(i).toJsonObject()["ID"].toInt()); });
        connect(tabs, &QTabBar::tabMoved, this, [this](int from, int to) {
            send("paneMove", tabs->tabData(to).toJsonObject()["ID"].toInt(),
                 QString::number(to + (from < to)));
        });
        connect(peer, &QTreeWidget::itemActivated, this,
                [this](auto *item, int) { send("paneOpen", Listing::id(peer->row(item))); });
        for (auto *list : {mainList, peer}) {
            connect(list, &QWidget::customContextMenuRequested, this,
                    [this, list](QPoint p) { listMenu(list, p); });
            list->pick = [this, list](Frame row, bool toggle) {
                send(list == peer ? "panePick" : "select", Listing::id(row), {}, {}, toggle);
            };
            connect(list, &QTreeWidget::itemClicked, this,
                    [list](auto *item, int) { list->pick(list->row(item), false); });
        }
        connect(mainList, &QTreeWidget::itemActivated, this,
                [this](auto *item, int) { enter(mainList->row(item)); });

        connect(mainList->header(), &QHeaderView::sectionClicked, this,
                [this](int i) { send("sort", 0, QStringList{"name", "type", "size", "modified"}.at(i)); });
        connect(&input, &QSocketNotifier::activated, this, [this] { receive(); });
        resize(1160, 720);
        send("state");
    }
};

int main(int argc, char **argv) {
    QApplication app(argc, argv);
    app.setApplicationName("FoldArc");
    Desktop window;
    window.show();
#ifdef FOLDARC_UI_TEST
    QTimer::singleShot(400, &window, [&] {
        const int code = window.verify();
        if (code)
            qWarning() << "desktop test step" << code;
        app.exit(code);
    });
#endif
    return app.exec();
}
